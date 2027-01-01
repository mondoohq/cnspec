// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// toolsServer serves fake cnspec tools in-process, in place of the bridge.
type toolsServer struct {
	mu    sync.Mutex
	calls []string // name and arguments
}

func fakeTools(t *testing.T) *toolsServer {
	ts := &toolsServer{}
	srv := &MCPServer{Name: "cnspec", Instructions: "Use query for live questions.", Tools: []Tool{
		{Name: "query", Description: "runs MQL", InputSchema: obj(map[string]any{"mql": str("MQL")}, "mql"),
			Call: func(_ context.Context, args json.RawMessage) (string, error) {
				ts.mu.Lock()
				ts.calls = append(ts.calls, "query "+string(args))
				ts.mu.Unlock()
				return `[{"name":"root","shell":"/bin/bash"}]`, nil
			}},
		{Name: "version", Description: "cnspec's version", InputSchema: obj(map[string]any{}),
			Call: func(_ context.Context, args json.RawMessage) (string, error) {
				ts.mu.Lock()
				ts.calls = append(ts.calls, "version "+string(args))
				ts.mu.Unlock()
				return "cnspec 13", nil
			}},
	}}
	old := startMCP
	startMCP = func(ctx context.Context, _ *acp.McpServerStdio, _ string, _ ...string) (*mcpClient, error) {
		cr, sw := io.Pipe() // client reads what the server writes
		sr, cw := io.Pipe()
		exited := make(chan struct{})
		go func() {
			_ = srv.Serve(context.Background(), sr, sw)
			sw.Close()
			close(exited)
		}()
		return connectMCP(ctx, cw, cr, exited)
	}
	t.Cleanup(func() { startMCP = old })
	return ts
}

func (ts *toolsServer) called() []string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return append([]string{}, ts.calls...)
}

// recSink records what the adapter tells the client.
type recSink struct {
	mu       sync.Mutex
	text     strings.Builder
	thoughts strings.Builder
	tools    []string // "start query", "completed query"…
}

func (s *recSink) SessionUpdate(_ context.Context, n acp.SessionNotification) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := n.Update
	switch {
	case u.AgentMessageChunk != nil && u.AgentMessageChunk.Content.Text != nil:
		s.text.WriteString(u.AgentMessageChunk.Content.Text.Text)
	case u.AgentThoughtChunk != nil && u.AgentThoughtChunk.Content.Text != nil:
		s.thoughts.WriteString(u.AgentThoughtChunk.Content.Text.Text)
	case u.ToolCall != nil:
		s.tools = append(s.tools, "start "+u.ToolCall.Title)
	case u.ToolCallUpdate != nil:
		if st, ok := u.ToolCallUpdate.Status.Value(); ok {
			s.tools = append(s.tools, string(st))
		}
	}
	return nil
}

func (s *recSink) RequestPermission(context.Context, acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
	return acp.RequestPermissionResponse{}, nil
}

func (s *recSink) all() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text.String() + "\n" + s.thoughts.String() + "\n" + strings.Join(s.tools, ",")
}

// fakeLLM is a model server that answers each request with the next of
// its scripted answers, the last one again when they run out.
type fakeLLM struct {
	t       *testing.T
	mu      sync.Mutex
	answers [][]string // lines per answer
	reqs    []map[string]any
	auth    []string
	block   chan struct{} // when set, the answer waits for it after its first line
}

func (f *fakeLLM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	f.reqs = append(f.reqs, body)
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	i := min(len(f.reqs)-1, len(f.answers)-1)
	lines := f.answers[i]
	f.mu.Unlock()
	for n, l := range lines {
		fmt.Fprintln(w, l)
		w.(http.Flusher).Flush()
		if n == 0 && f.block != nil {
			select {
			case <-f.block:
			case <-r.Context().Done():
				return
			}
		}
	}
}

func (f *fakeLLM) requests() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any{}, f.reqs...)
}

// sse is an OpenAI stream chunk.
func sse(delta map[string]any, finish string) string {
	choice := map[string]any{"index": 0, "delta": delta}
	if finish != "" {
		choice["finish_reason"] = finish
	}
	b, _ := json.Marshal(map[string]any{"choices": []any{choice}})
	return "data: " + string(b)
}

func callDelta(index int, id, name, args string) map[string]any {
	c := map[string]any{"index": index, "function": map[string]any{"arguments": args}}
	if id != "" {
		c["id"], c["type"] = id, "function"
		c["function"].(map[string]any)["name"] = name
	}
	return map[string]any{"tool_calls": []any{c}}
}

// llmSession starts the adapter on the server at base.
func llmSession(t *testing.T, f Found) (*llmAdapter, *recSink) {
	t.Helper()
	sink := &recSink{}
	a := newLLMAdapter(f, t.TempDir(), sink)
	t.Cleanup(func() { a.Close() })
	_, err := a.Initialize(t.Context(), acp.InitializeRequest{})
	require.NoError(t, err)
	_, err = a.NewSession(t.Context(), acp.NewSessionRequest{Cwd: t.TempDir(),
		McpServers: []acp.McpServer{{Stdio: &acp.McpServerStdio{Name: "cnspec", Command: "cnspec"}}}})
	require.NoError(t, err)
	return a, sink
}

func openaiFound(base string) Found {
	return Found{Spec: Spec{ID: "lmstudio", Name: "LM Studio", Adapter: adapterOpenAI},
		LLM: &LLM{BaseURL: base, Model: "m", Models: []LLMModel{{Name: "m"}}}}
}

func prompt(t *testing.T, a *llmAdapter, text string) (acp.StopReason, error) {
	resp, err := a.Prompt(t.Context(), acp.PromptRequest{Prompt: []acp.ContentBlock{acp.TextBlock(text)}})
	return resp.StopReason, err
}

func TestLLMStreamedText(t *testing.T) {
	fakeTools(t)
	f := &fakeLLM{t: t, answers: [][]string{{
		sse(map[string]any{"reasoning_content": "plan it. "}, ""),
		sse(map[string]any{"content": "He"}, ""),
		sse(map[string]any{"content": "llo <th"}, ""),
		sse(map[string]any{"content": "ink>hmm</th"}, ""),
		sse(map[string]any{"content": "ink>world"}, "stop"),
		"data: [DONE]",
	}}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	a, sink := llmSession(t, openaiFound(srv.URL+"/v1"))
	stop, err := prompt(t, a, "hi")
	require.NoError(t, err)
	assert.Equal(t, acp.StopReasonEndTurn, stop)
	assert.Equal(t, "Hello world", sink.text.String(), "<think> is not the answer")
	assert.Equal(t, "plan it. hmm", sink.thoughts.String())

	req := f.requests()[0]
	assert.Equal(t, true, req["stream"])
	assert.Equal(t, "m", req["model"])
	msgs := req["messages"].([]any)
	assert.Contains(t, msgs[0].(map[string]any)["content"], Instructions(false), "cnspec's instructions, as the system prompt")
	assert.Equal(t, "hi", msgs[1].(map[string]any)["content"])
	tools := req["tools"].([]any)
	require.Len(t, tools, 2)
	fn := tools[0].(map[string]any)["function"].(map[string]any)
	assert.Equal(t, "query", fn["name"])
	assert.Equal(t, []any{"mql"}, fn["parameters"].(map[string]any)["required"], "the bridge's schema")
}

func TestLLMToolCallAcrossChunks(t *testing.T) {
	ts := fakeTools(t)
	f := &fakeLLM{t: t, answers: [][]string{{
		sse(callDelta(0, "c1", "query", ""), ""),
		sse(callDelta(0, "", "", `{"mq`), ""),
		sse(callDelta(0, "", "", `l":"users.where(shell != /nologin/)"}`), ""),
		sse(map[string]any{}, "tool_calls"),
		"data: [DONE]",
	}, {
		sse(map[string]any{"content": "root has a login shell."}, "stop"),
		"data: [DONE]",
	}}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	a, sink := llmSession(t, openaiFound(srv.URL+"/v1"))
	stop, err := prompt(t, a, "which users have a login shell?")
	require.NoError(t, err)
	assert.Equal(t, acp.StopReasonEndTurn, stop)
	assert.Equal(t, []string{`query {"mql":"users.where(shell != /nologin/)"}`}, ts.called())
	assert.Equal(t, []string{"start cnspec: query", "completed"}, sink.tools)
	assert.Equal(t, "root has a login shell.", sink.text.String())

	reqs := f.requests()
	require.Len(t, reqs, 2)
	msgs := reqs[1]["messages"].([]any)
	asst := msgs[2].(map[string]any)
	assert.Equal(t, "assistant", asst["role"])
	call := asst["tool_calls"].([]any)[0].(map[string]any)
	assert.Equal(t, "c1", call["id"])
	tool := msgs[3].(map[string]any)
	assert.Equal(t, "tool", tool["role"])
	assert.Equal(t, "c1", tool["tool_call_id"])
	assert.Contains(t, tool["content"], "/bin/bash")
}

func TestLLMParallelToolCalls(t *testing.T) {
	ts := fakeTools(t)
	f := &fakeLLM{t: t, answers: [][]string{{
		sse(callDelta(0, "a", "query", `{"mql":`), ""),
		sse(callDelta(1, "b", "version", `{`), ""),
		sse(callDelta(0, "", "", `"users"}`), ""),
		sse(callDelta(1, "", "", `}`), "tool_calls"),
		"data: [DONE]",
	}, {
		sse(map[string]any{"content": "ok"}, "stop"),
	}}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	a, _ := llmSession(t, openaiFound(srv.URL+"/v1"))
	_, err := prompt(t, a, "both")
	require.NoError(t, err)
	assert.Equal(t, []string{`query {"mql":"users"}`, "version {}"}, ts.called())
	msgs := f.requests()[1]["messages"].([]any)
	require.Len(t, msgs, 5)
	assert.Equal(t, "a", msgs[3].(map[string]any)["tool_call_id"])
	assert.Equal(t, "b", msgs[4].(map[string]any)["tool_call_id"])
}

func TestLLMRoundCap(t *testing.T) {
	fakeTools(t)
	old := maxToolRounds
	maxToolRounds = 3
	t.Cleanup(func() { maxToolRounds = old })
	f := &fakeLLM{t: t, answers: [][]string{{
		sse(callDelta(0, "x", "version", `{}`), "tool_calls"),
	}}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	a, sink := llmSession(t, openaiFound(srv.URL+"/v1"))
	stop, err := prompt(t, a, "loop")
	require.NoError(t, err)
	assert.Equal(t, acp.StopReasonMaxTurnRequests, stop)
	assert.Len(t, f.requests(), 3)
	assert.Contains(t, sink.text.String(), "called tools 3 times")
}

func TestLLMCancel(t *testing.T) {
	fakeTools(t)
	f := &fakeLLM{t: t, block: make(chan struct{}), answers: [][]string{{
		sse(map[string]any{"content": "thinking about it"}, ""),
		sse(map[string]any{"content": " never"}, "stop"),
	}}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	defer close(f.block)
	a, sink := llmSession(t, openaiFound(srv.URL+"/v1"))
	done := make(chan acp.StopReason, 1)
	go func() {
		stop, _ := prompt(t, a, "slow")
		done <- stop
	}()
	require.Eventually(t, func() bool { return strings.Contains(sink.all(), "thinking about it") }, 2*time.Second, time.Millisecond)
	require.NoError(t, a.Cancel(t.Context(), acp.CancelNotification{}))
	select {
	case stop := <-done:
		assert.Equal(t, acp.StopReasonCancelled, stop)
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not end the turn")
	}
	assert.NotContains(t, sink.all(), "never")
}

func TestLLMServerDown(t *testing.T) {
	fakeTools(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	base := "http://" + ln.Addr().String() + "/v1"
	ln.Close()
	f := Found{Spec: Spec{ID: "ollama", Name: "Ollama", Adapter: adapterOpenAI},
		LLM: &LLM{BaseURL: base, Model: "qwen3:4b", Native: true}}
	a, _ := llmSession(t, f)
	_, err = prompt(t, a, "hi")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Ollama does not answer")
	assert.Contains(t, err.Error(), "ollama serve")
}

// fakeOllama is Ollama's own API: three models, one without tools, one
// with a small context.
func fakeOllama(t *testing.T, chat [][]string) (*httptest.Server, *fakeLLM) {
	f := &fakeLLM{t: t, answers: chat}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/tags", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"models":[{"name":"gemma3:4b","details":{"parameter_size":"4.3B"}},
			{"name":"llama3.1:8b","details":{"parameter_size":"8.0B"}},
			{"name":"qwen3:4b","details":{"parameter_size":"4.0B"}}]}`)
	})
	mux.HandleFunc("/api/show", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Model string }
		_ = json.NewDecoder(r.Body).Decode(&b)
		switch b.Model {
		case "gemma3:4b":
			fmt.Fprint(w, `{"capabilities":["completion","vision"],"model_info":{"gemma3.context_length":131072}}`)
		case "llama3.1:8b":
			fmt.Fprint(w, `{"capabilities":["completion","tools"],"model_info":{"llama.context_length":4096}}`)
		default:
			fmt.Fprint(w, `{"capabilities":["completion","tools","thinking"],"model_info":{"qwen3.context_length":40960}}`)
		}
	})
	mux.Handle("/api/chat", f)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, f
}

func withPresets(t *testing.T, bases ...string) {
	old := llmPresets
	llmPresets = slicesCloneSet(old, bases)
	t.Cleanup(func() { llmPresets = old })
}

func slicesCloneSet(ps []llmPreset, bases []string) []llmPreset {
	out := append([]llmPreset{}, ps...)
	for i, b := range bases {
		out[i].base = b
	}
	return out
}

func closedBase(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	return "http://" + ln.Addr().String() + "/v1"
}

func TestOllamaModels(t *testing.T) {
	ts := fakeTools(t)
	line := func(v map[string]any) string { b, _ := json.Marshal(v); return string(b) }
	srv, chat := fakeOllama(t, [][]string{{
		line(map[string]any{"message": map[string]any{"role": "assistant", "thinking": "use query"}}),
		line(map[string]any{"message": map[string]any{"role": "assistant", "tool_calls": []any{
			map[string]any{"function": map[string]any{"name": "query", "arguments": map[string]any{"mql": "users"}}}}}}),
		line(map[string]any{"done": true, "done_reason": "stop"}),
	}, {
		line(map[string]any{"message": map[string]any{"role": "assistant", "content": "root"}}),
		line(map[string]any{"done": true, "done_reason": "stop"}),
	}})
	withPresets(t, srv.URL+"/v1", closedBase(t), closedBase(t))
	probe := DetectLLM(t.Context(), func(string) string { return "" }, "")
	require.Len(t, probe.Found, 1)
	f := probe.Found[0]
	assert.Equal(t, "ollama", f.ID)
	var names []string
	for _, m := range f.LLM.Models {
		names = append(names, m.Name)
	}
	assert.ElementsMatch(t, []string{"llama3.1:8b", "qwen3:4b"}, names, "only models with tools")
	assert.Equal(t, "qwen3:4b", f.LLM.Model, "the larger model has too small a context")
	assert.Empty(t, f.LLM.Note())
	require.NoError(t, f.LLM.SetModel("llama3.1:8b"))
	assert.Contains(t, f.LLM.Note(), "small context (4096 tokens)")
	assert.Error(t, f.LLM.SetModel("gemma3:4b"), "it cannot use tools")
	require.NoError(t, f.LLM.SetModel("qwen3:4b"))

	a, sink := llmSession(t, f)
	_, err := prompt(t, a, "users?")
	require.NoError(t, err)
	assert.Equal(t, []string{`query {"mql":"users"}`}, ts.called())
	assert.Equal(t, "root", sink.text.String())
	assert.Equal(t, "use query", sink.thoughts.String())
	reqs := chat.requests()
	require.Len(t, reqs, 2)
	assert.Equal(t, map[string]any{"num_ctx": float64(32768)}, reqs[0]["options"], "the context Ollama's default lacks")
	msgs := reqs[1]["messages"].([]any)
	assert.Equal(t, "query", msgs[3].(map[string]any)["tool_name"])
}

func TestDetectLLMHints(t *testing.T) {
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "ollama"), []byte("#!/bin/sh\n"), 0o755))
	withPresets(t, closedBase(t), closedBase(t), closedBase(t))
	probe := DetectLLM(t.Context(), func(string) string { return "" }, bin)
	assert.Empty(t, probe.Found)
	assert.Equal(t, []string{"Start Ollama: run `ollama serve`, then Check again."}, probe.Hints)

	probe = DetectLLM(t.Context(), func(string) string { return "" }, t.TempDir())
	assert.Empty(t, probe.Hints, "nothing installed, nothing to say")
}

// A server on another machine is used only when the user names it.
func TestLLMRemoteOnlyWhenSet(t *testing.T) {
	for h, want := range map[string]bool{"": true, "0.0.0.0": true, "127.0.0.1:11500": true, "localhost": true,
		"http://[::1]:11434": true, "gpu-box:11434": false, "10.0.0.7": false, "https://ollama.example.com": false} {
		_, ok := ollamaBase(h)
		assert.Equal(t, want, ok, h)
	}
	base, _ := ollamaBase("0.0.0.0:11500")
	assert.Equal(t, "http://127.0.0.1:11500/v1", base)

	withPresets(t, closedBase(t), closedBase(t), closedBase(t))
	env := map[string]string{"OLLAMA_HOST": "gpu-box:11434"}
	probe := DetectLLM(t.Context(), func(k string) string { return env[k] }, "")
	assert.Empty(t, probe.Found)
	assert.Contains(t, probe.Hints[0], EnvLLMBaseURL)

	// named: used, and the panel says where data goes
	env = map[string]string{EnvLLMBaseURL: "https://llm.example.com/v1", EnvLLMModel: "big"}
	old := probeTimeout
	probeTimeout = 50 * time.Millisecond
	t.Cleanup(func() { probeTimeout = old })
	probe = DetectLLM(t.Context(), func(k string) string { return env[k] }, "")
	require.Len(t, probe.Found, 1)
	f := probe.Found[0]
	assert.Equal(t, "llm.example.com", f.LLM.Remote)
	assert.Equal(t, "big", f.LLM.Model)
	assert.Contains(t, f.LLM.Note(), "sends your questions, query results and findings to llm.example.com")

	// a key goes over https only
	_, err := probeCustom(t.Context(), "http://10.0.0.7/v1", "m", "K", func(string) string { return "x" })
	assert.ErrorContains(t, err, "use https")
	_, err = probeCustom(t.Context(), "https://user:pw@h/v1", "m", "", func(string) string { return "" })
	assert.Error(t, err)
}

// The server the user names comes before the ones found at their default
// ports, so it is the one used without a choice.
func TestDetectLLMNamedServerFirst(t *testing.T) {
	models := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"m"}]}`)
	}))
	defer models.Close()
	withPresets(t, closedBase(t), models.URL+"/v1", closedBase(t))
	env := map[string]string{EnvLLMBaseURL: models.URL + "/v1"}
	probe := DetectLLM(t.Context(), func(k string) string { return env[k] }, "")
	require.Len(t, probe.Found, 2)
	assert.Equal(t, "custom", probe.Found[0].ID)
	assert.Equal(t, "lmstudio", probe.Found[1].ID)
}

// A server that another user of the machine runs at a default port is not
// offered, and gets no request once it took the place of the one found. The
// user can still name it.
func TestDetectLLMOthersServer(t *testing.T) {
	var asked atomic.Int32
	models := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		fmt.Fprint(w, `{"data":[{"id":"m"}]}`)
	}))
	defer models.Close()
	withPresets(t, closedBase(t), models.URL+"/v1", models.URL+"/v1")
	none := func(string) string { return "" }
	found := DetectLLM(t.Context(), none, "").Found
	require.Len(t, found, 2)

	old := isOthersServer
	isOthersServer = func(port int) bool { return strings.HasSuffix(models.URL, fmt.Sprintf(":%d", port)) }
	t.Cleanup(func() { isOthersServer = old })
	asked.Store(0)
	probe := DetectLLM(t.Context(), none, "")
	assert.Empty(t, probe.Found)
	assert.Equal(t, []string{"LM Studio's port is used by another user of this machine; set CNSPEC_LLM_BASE_URL to use that server."}, probe.Hints)
	_, err := (&openaiChat{l: found[0].LLM}).chat(t.Context(), nil, nil, llmStream{text: func(string) {}, thought: func(string) {}})
	assert.ErrorIs(t, err, errOthersServer)
	assert.Zero(t, asked.Load())

	env := map[string]string{EnvLLMBaseURL: models.URL + "/v1"}
	probe = DetectLLM(t.Context(), func(k string) string { return env[k] }, "")
	require.Len(t, probe.Found, 1)
	assert.Equal(t, "custom", probe.Found[0].ID)
}

// An answer has a size limit, and a limit on its tool calls: past either, the
// turn ends with an error and no tool runs.
func TestLLMAnswerLimits(t *testing.T) {
	ts := fakeTools(t)
	calls := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, `%s{"index":%d,"id":"c%d","function":{"name":"version","arguments":"{}"}}`, map[bool]string{true: ","}[i > 0], i, i)
		}
		return `data: {"choices":[{"delta":{"tool_calls":[` + b.String() + `]}}]}`
	}
	done := `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`
	srv := httptest.NewServer(&fakeLLM{t: t, answers: [][]string{{calls(maxToolCalls + 1)}, {calls(maxToolCalls)}, {done}}})
	defer srv.Close()
	a, _ := llmSession(t, openaiFound(srv.URL+"/v1"))
	_, err := prompt(t, a, "go")
	assert.ErrorContains(t, err, "65 tools at once")
	assert.Empty(t, ts.called())
	_, err = prompt(t, a, "go")
	require.NoError(t, err)
	assert.Len(t, ts.called(), maxToolCalls)

	old := maxAnswer
	maxAnswer = 1 << 20
	t.Cleanup(func() { maxAnswer = old })
	line := `data: {"choices":[{"delta":{"content":"` + strings.Repeat("x", 1<<10) + `"}}]}`
	big := httptest.NewServer(&fakeLLM{t: t, answers: [][]string{slices.Repeat([]string{line}, 1100)}})
	defer big.Close()
	b, _ := llmSession(t, openaiFound(big.URL+"/v1"))
	_, err = prompt(t, b, "go")
	assert.ErrorContains(t, err, "larger than 1 MB")
}

// The API key: read from the variable the user names, sent only to the
// configured host, never to the tools' server, never in an error.
func TestLLMKey(t *testing.T) {
	const key = "sk-test-0123456789"
	t.Setenv("TEST_LLM_KEY", key)
	other := &fakeLLM{t: t, answers: [][]string{{sse(map[string]any{"content": "moved"}, "stop")}}}
	otherSrv := httptest.NewServer(other)
	defer otherSrv.Close()
	var seen []string
	main := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"m"}]}`)
		case "/bad/v1/chat/completions":
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":{"message":"bad key `+key+`"}}`)
		default:
			http.Redirect(w, r, otherSrv.URL+"/v1/chat/completions", http.StatusTemporaryRedirect)
		}
	}))
	defer main.Close()

	env := map[string]string{EnvLLMBaseURL: main.URL + "/v1", EnvLLMKeyEnv: "TEST_LLM_KEY", "TEST_LLM_KEY": key}
	withPresets(t, closedBase(t), closedBase(t), closedBase(t))
	probe := DetectLLM(t.Context(), func(k string) string { return env[k] }, "")
	require.Len(t, probe.Found, 1)
	f := probe.Found[0]
	assert.Equal(t, "TEST_LLM_KEY", f.LLM.KeyEnv)
	assert.Empty(t, f.LLM.Remote, "this machine")
	b, _ := json.Marshal(f.LLM)
	assert.NotContains(t, string(b), key, "the server holds the variable's name, not the key")

	fakeTools(t)
	a, sink := llmSession(t, f)
	_, err := prompt(t, a, "hi")
	require.NoError(t, err)
	assert.Equal(t, "moved", sink.text.String())
	assert.Equal(t, []string{"Bearer " + key, "Bearer " + key}, seen, "the configured host gets the key")
	assert.Equal(t, []string{""}, other.auth, "a redirect to another host does not")

	f.LLM.BaseURL = main.URL + "/bad/v1"
	_, err = prompt(t, a, "again")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), key)
	assert.NotContains(t, sink.all(), key)

	// the tools' server does not get the variable
	env2 := serverEnv([]string{"PATH=/bin", "TEST_LLM_KEY=" + key}, &acp.McpServerStdio{Env: []acp.EnvVariable{{Name: "A", Value: "b"}}}, []string{"TEST_LLM_KEY"})
	assert.Equal(t, []string{"PATH=/bin", "A=b"}, env2)
}

// chatFunc is a chatAPI from a function.
type chatFunc func() (llmTurn, error)

func (f chatFunc) chat(context.Context, []llmMsg, []Tool, llmStream) (llmTurn, error) { return f() }

// The session can close while the server's answer, with a tool call in it, is
// on its way: the turn ends and the tool does not run.
func TestLLMCloseDuringATurn(t *testing.T) {
	ts := fakeTools(t)
	a, _ := llmSession(t, openaiFound("http://unused"))
	a.api = chatFunc(func() (llmTurn, error) {
		a.Close()
		return llmTurn{Calls: []llmCall{{ID: "1", Name: "version"}}}, nil
	})
	stop, err := prompt(t, a, "version?")
	require.NoError(t, err)
	assert.Equal(t, acp.StopReasonCancelled, stop)
	assert.Empty(t, ts.called())

	_, err = prompt(t, a, "again?")
	assert.ErrorContains(t, err, "closed")
}

// A tool call without a name is left out, as with the OpenAI API.
func TestOllamaCallWithoutAName(t *testing.T) {
	srv := httptest.NewServer(&fakeLLM{t: t, answers: [][]string{{
		`{"message":{"content":"hi","tool_calls":[{"function":{"name":"","arguments":{}}}]}}`,
		`{"done":true,"done_reason":"stop"}`,
	}}})
	defer srv.Close()
	turn, err := (&ollamaChat{l: openaiFound(srv.URL + "/v1").LLM}).chat(t.Context(), nil, nil, llmStream{text: func(string) {}, thought: func(string) {}})
	require.NoError(t, err)
	assert.Equal(t, "hi", turn.Content)
	assert.Empty(t, turn.Calls)
}
