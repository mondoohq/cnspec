// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package agent

// This adapter presents a model server as an ACP agent: Ollama, LM Studio,
// llama.cpp or any server with an OpenAI-compatible chat API (llm.go finds
// them). cnspec runs the conversation itself: it sends the messages and
// cnspec's tools to POST {base}/chat/completions, streams the answer, runs
// the tool calls the model makes, and sends their results back, until the
// model answers without a tool call or makes too many rounds of them.
//
// The tools are the ones every agent gets: the adapter starts cnspec's
// stdio bridge from session/new and speaks MCP to it (mcpclient.go). So
// the schemas leave out secrets, queries that run commands wait for the
// user's approval, and the scan tool only offers a form; the model has no
// other tool. For Ollama the adapter uses its own chat API, which takes
// the context size: Ollama's default context is too small for cnspec's
// tools. Both APIs run through the same loop (chatAPI).

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	acp "github.com/coder/acp-go-sdk"
)

// maxToolRounds bounds the model's tool calls in one turn. A group of ten
// requirements takes a few calls each (guides/checks.md).
var maxToolRounds = 40

// maxToolCalls bounds the tool calls of one answer, and maxAnswer the bytes a
// server streams for it.
const maxToolCalls = 64

var maxAnswer = 64 << 20

// idleTimeout ends a streamed answer that stops arriving.
var idleTimeout = 2 * time.Minute

// llmMsg is one message of the conversation.
type llmMsg struct {
	Role    string // system, user, assistant, tool
	Content string
	Calls   []llmCall // the assistant's tool calls
	CallID  string    // a tool result: the call it answers
	Name    string    // a tool result: the tool
}

// llmCall is a tool call; Args is JSON text.
type llmCall struct {
	ID, Name, Args string
}

// llmTurn is the model's answer to the messages so far.
type llmTurn struct {
	Content string
	Calls   []llmCall
	Finish  string
}

// llmStream receives the answer as it streams: text for the user, and the
// model's thoughts.
type llmStream struct {
	text, thought func(string)
}

// chatAPI is one way to ask a model server: the OpenAI-compatible API, or
// Ollama's own.
type chatAPI interface {
	chat(ctx context.Context, msgs []llmMsg, tools []Tool, out llmStream) (llmTurn, error)
}

type llmAdapter struct {
	f    Found
	dir  string
	sink Sink
	api  chatAPI

	mu      sync.Mutex
	mcp     *mcpClient
	session acp.SessionId
	history []llmMsg
	turn    context.CancelFunc
}

func newLLMAdapter(f Found, dir string, sink Sink) *llmAdapter {
	a := &llmAdapter{f: f, dir: dir, sink: sink}
	if f.LLM.Native {
		a.api = &ollamaChat{l: f.LLM}
	} else {
		a.api = &openaiChat{l: f.LLM}
	}
	return a
}

func (a *llmAdapter) Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{
		ProtocolVersion: ProtocolVersion,
		AgentInfo:       &acp.Implementation{Name: a.f.Name + " (cnspec adapter)", Version: "1"},
		AuthMethods:     []acp.AuthMethod{},
	}, nil
}

func (a *llmAdapter) NewSession(ctx context.Context, req acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	var server *acp.McpServerStdio
	for _, s := range req.McpServers {
		if s.Stdio != nil {
			server = s.Stdio
		}
	}
	if server == nil {
		return acp.NewSessionResponse{}, errors.New("no tools to offer the model")
	}
	c, err := startMCP(ctx, server, req.Cwd, a.f.LLM.KeyEnv)
	if err != nil {
		return acp.NewSessionResponse{}, err
	}
	system := Instructions(false) + "\n\nCall the tools with JSON arguments that match their schemas. Answer in plain, short text."
	a.mu.Lock()
	a.mcp, a.session = c, "llm-1"
	a.history = []llmMsg{{Role: "system", Content: system}}
	a.mu.Unlock()
	return acp.NewSessionResponse{SessionId: a.session}, nil
}

func (a *llmAdapter) Prompt(ctx context.Context, req acp.PromptRequest) (acp.PromptResponse, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a.mu.Lock()
	if a.turn != nil {
		a.mu.Unlock()
		return acp.PromptResponse{}, errors.New("a turn is already running")
	}
	a.turn = cancel
	a.history = append(a.history, llmMsg{Role: "user", Content: promptText(req.Prompt)})
	kept := len(a.history)
	tools := a.mcp // Close clears it, also while the turn runs
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.turn = nil
		a.mu.Unlock()
	}()

	if tools == nil {
		return acp.PromptResponse{}, errors.New("the session is closed")
	}
	stop, err := a.loop(ctx, tools)
	if ctx.Err() != nil {
		stop, err = acp.StopReasonCancelled, nil
	}
	if stop == acp.StopReasonCancelled || err != nil {
		a.mu.Lock()
		a.history = a.history[:kept] // no unanswered tool calls
		a.mu.Unlock()
	}
	return acp.PromptResponse{StopReason: stop}, err
}

// loop asks the model and runs its tool calls until it answers.
func (a *llmAdapter) loop(ctx context.Context, tools *mcpClient) (acp.StopReason, error) {
	update := func(u acp.SessionUpdate) {
		_ = a.sink.SessionUpdate(ctx, acp.SessionNotification{SessionId: a.session, Update: u})
	}
	out := llmStream{
		text:    func(s string) { update(acp.UpdateAgentMessageText(s)) },
		thought: func(s string) { update(acp.UpdateAgentThoughtText(s)) },
	}
	for round := 0; ; round++ {
		if round == maxToolRounds {
			out.text(fmt.Sprintf("\n\n(stopped: the model called tools %d times in a row; ask again to go on)", maxToolRounds))
			return acp.StopReasonMaxTurnRequests, nil
		}
		a.mu.Lock()
		msgs := append([]llmMsg{}, a.history...)
		a.mu.Unlock()
		turn, err := a.api.chat(ctx, msgs, tools.tools, out)
		if err != nil {
			return "", a.serverError(err)
		}
		a.mu.Lock()
		a.history = append(a.history, llmMsg{Role: "assistant", Content: turn.Content, Calls: turn.Calls})
		a.mu.Unlock()
		if len(turn.Calls) == 0 {
			if turn.Finish == "length" {
				return acp.StopReasonMaxTokens, nil
			}
			return acp.StopReasonEndTurn, nil
		}
		if len(turn.Calls) > maxToolCalls {
			return "", a.serverError(fmt.Errorf("the model called %d tools at once; at most %d run", len(turn.Calls), maxToolCalls))
		}
		for _, c := range turn.Calls {
			if ctx.Err() != nil {
				return acp.StopReasonCancelled, nil
			}
			result := a.run(ctx, tools, c, update)
			if ctx.Err() != nil {
				return acp.StopReasonCancelled, nil
			}
			a.mu.Lock()
			a.history = append(a.history, llmMsg{Role: "tool", Content: result, CallID: c.ID, Name: c.Name})
			a.mu.Unlock()
		}
	}
}

// run runs one tool call, showing it in the chat, and returns what the
// model reads.
func (a *llmAdapter) run(ctx context.Context, tools *mcpClient, c llmCall, update func(acp.SessionUpdate)) string {
	id := acp.ToolCallId(c.ID)
	var input any
	valid := json.Unmarshal([]byte(cmpOr(c.Args, "{}")), &input) == nil
	update(acp.StartToolCall(id, "cnspec: "+c.Name, acp.WithStartKind(toolKind(tools.tools, c.Name)),
		acp.WithStartStatus(acp.ToolCallStatusInProgress), acp.WithStartRawInput(input)))
	text, isErr := "", true
	switch {
	case !valid:
		text = "the arguments are not valid JSON; call the tool again with a JSON object"
	default:
		var err error
		text, isErr, err = tools.callTool(ctx, c.Name, json.RawMessage(cmpOr(c.Args, "{}")))
		if err != nil {
			text = err.Error()
		}
	}
	status := acp.ToolCallStatusCompleted
	if isErr {
		status = acp.ToolCallStatusFailed
	}
	update(acp.UpdateToolCall(id, acp.WithUpdateStatus(status),
		acp.WithUpdateContent([]acp.ToolCallContent{acp.ToolContent(acp.TextBlock(text))})))
	return text
}

func cmpOr(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

// serverError says what went wrong with the server, for the user.
func (a *llmAdapter) serverError(err error) error {
	var hint string
	if strings.Contains(err.Error(), "connection refused") {
		hint = "is it running?"
		if a.f.ID == "ollama" {
			hint = "start it with `ollama serve`"
		}
		return fmt.Errorf("%s does not answer at %s: %s", a.f.Name, a.f.LLM.BaseURL, hint)
	}
	return fmt.Errorf("%s: %w", a.f.Name, err)
}

func (a *llmAdapter) Cancel(context.Context, acp.CancelNotification) error {
	a.mu.Lock()
	cancel := a.turn
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

func (a *llmAdapter) Close() error {
	_ = a.Cancel(context.Background(), acp.CancelNotification{})
	a.mu.Lock()
	c := a.mcp
	a.mcp = nil
	a.mu.Unlock()
	if c != nil {
		c.Close()
	}
	return nil
}

// stream posts body to u and hands each line of the answer to line; it
// ends the request when no line comes for idleTimeout.
func (l *LLM) stream(ctx context.Context, u string, body any, line func([]byte) (done bool, err error)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := l.request(ctx, http.MethodPost, u, strings.NewReader(string(b)))
	if err != nil {
		return err
	}
	idle := errors.New("the model server stopped answering")
	timer := time.AfterFunc(idleTimeout, func() { cancel(idle) })
	defer timer.Stop()
	resp, err := l.client().Do(req)
	if err != nil {
		if errors.Is(context.Cause(ctx), idle) {
			return idle
		}
		return l.scrub(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return l.statusError(resp)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	size := 0
	for sc.Scan() {
		timer.Reset(idleTimeout)
		if size += len(sc.Bytes()) + 1; size > maxAnswer {
			return fmt.Errorf("the model server's answer is larger than %d MB", maxAnswer>>20)
		}
		done, err := line(sc.Bytes())
		if err != nil || done {
			return err
		}
	}
	if errors.Is(context.Cause(ctx), idle) {
		return idle
	}
	if err := sc.Err(); err != nil && !errors.Is(err, io.EOF) {
		return l.scrub(err)
	}
	return nil
}

// openaiChat is POST {base}/chat/completions with stream: true.
type openaiChat struct{ l *LLM }

func (c *openaiChat) chat(ctx context.Context, msgs []llmMsg, tools []Tool, out llmStream) (llmTurn, error) {
	var wire []map[string]any
	for _, m := range msgs {
		w := map[string]any{"role": m.Role, "content": m.Content}
		if len(m.Calls) > 0 {
			var calls []map[string]any
			for _, tc := range m.Calls {
				calls = append(calls, map[string]any{"id": tc.ID, "type": "function",
					"function": map[string]any{"name": tc.Name, "arguments": cmpOr(tc.Args, "{}")}})
			}
			w["tool_calls"] = calls
		}
		if m.Role == "tool" {
			w["tool_call_id"] = m.CallID
		}
		wire = append(wire, w)
	}
	body := map[string]any{"model": c.l.Model, "messages": wire, "stream": true, "tools": toolDefs(tools)}

	var turn llmTurn
	var content strings.Builder
	think := thinkFilter{out: out}
	calls := map[int]*llmCall{}
	var order []int
	err := c.l.stream(ctx, c.l.BaseURL+"/chat/completions", body, func(line []byte) (bool, error) {
		data, ok := strings.CutPrefix(string(line), "data:")
		if !ok {
			return false, nil
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			return true, nil
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
					Reasoning        string `json:"reasoning"`
					ToolCalls        []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return false, nil // a line cnspec does not know
		}
		if chunk.Error != nil {
			return true, errors.New(chunk.Error.Message)
		}
		for _, ch := range chunk.Choices {
			d := ch.Delta
			if r := d.ReasoningContent + d.Reasoning; r != "" {
				out.thought(r)
			}
			if d.Content != "" {
				content.WriteString(think.write(d.Content))
			}
			for _, tc := range d.ToolCalls {
				call := calls[tc.Index]
				if call == nil {
					call = &llmCall{}
					calls[tc.Index] = call
					order = append(order, tc.Index)
				}
				if tc.ID != "" {
					call.ID = tc.ID
				}
				call.Name += tc.Function.Name
				call.Args += tc.Function.Arguments
			}
			if ch.FinishReason != "" {
				turn.Finish = ch.FinishReason
			}
		}
		return false, nil
	})
	content.WriteString(think.flush())
	if err != nil {
		return llmTurn{}, err
	}
	turn.Content = content.String()
	for _, i := range order {
		call := *calls[i]
		if call.Name == "" {
			continue
		}
		if call.ID == "" {
			call.ID = fmt.Sprintf("call_%d_%d", len(msgs), i)
		}
		turn.Calls = append(turn.Calls, call)
	}
	return turn, nil
}

// toolDefs are the tools as function definitions.
func toolDefs(tools []Tool) []map[string]any {
	var out []map[string]any
	for _, t := range tools {
		out = append(out, map[string]any{"type": "function", "function": map[string]any{
			"name": t.Name, "description": t.Description, "parameters": t.InputSchema}})
	}
	return out
}

// ollamaChat is Ollama's POST /api/chat, which streams lines of JSON and
// takes the context size.
type ollamaChat struct{ l *LLM }

func (c *ollamaChat) chat(ctx context.Context, msgs []llmMsg, tools []Tool, out llmStream) (llmTurn, error) {
	var wire []map[string]any
	for _, m := range msgs {
		w := map[string]any{"role": m.Role, "content": m.Content}
		if len(m.Calls) > 0 {
			var calls []map[string]any
			for _, tc := range m.Calls {
				var args any = map[string]any{}
				_ = json.Unmarshal([]byte(cmpOr(tc.Args, "{}")), &args)
				calls = append(calls, map[string]any{"function": map[string]any{"name": tc.Name, "arguments": args}})
			}
			w["tool_calls"] = calls
		}
		if m.Role == "tool" {
			w["tool_name"] = m.Name
		}
		wire = append(wire, w)
	}
	body := map[string]any{"model": c.l.Model, "messages": wire, "stream": true, "tools": toolDefs(tools)}
	if n := c.l.model().Context; n > 0 {
		body["options"] = map[string]any{"num_ctx": min(n, maxContext)}
	} else {
		body["options"] = map[string]any{"num_ctx": smallContext}
	}

	var turn llmTurn
	var content strings.Builder
	think := thinkFilter{out: out}
	err := c.l.stream(ctx, strings.TrimSuffix(c.l.BaseURL, "/v1")+"/api/chat", body, func(line []byte) (bool, error) {
		var chunk struct {
			Message struct {
				Content   string `json:"content"`
				Thinking  string `json:"thinking"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string          `json:"name"`
						Arguments json.RawMessage `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			Done       bool   `json:"done"`
			DoneReason string `json:"done_reason"`
			Error      string `json:"error"`
		}
		if err := json.Unmarshal(line, &chunk); err != nil {
			return false, nil
		}
		if chunk.Error != "" {
			return true, errors.New(chunk.Error)
		}
		if chunk.Message.Thinking != "" {
			out.thought(chunk.Message.Thinking)
		}
		if chunk.Message.Content != "" {
			content.WriteString(think.write(chunk.Message.Content))
		}
		for _, tc := range chunk.Message.ToolCalls {
			args := string(tc.Function.Arguments)
			var s string
			if json.Unmarshal(tc.Function.Arguments, &s) == nil {
				args = s // some models send the arguments as a string
			}
			if tc.Function.Name == "" {
				continue
			}
			id := tc.ID
			if id == "" {
				id = fmt.Sprintf("call_%d_%d", len(msgs), len(turn.Calls))
			}
			turn.Calls = append(turn.Calls, llmCall{ID: id, Name: tc.Function.Name, Args: args})
		}
		if chunk.Done {
			turn.Finish = chunk.DoneReason
			return true, nil
		}
		return false, nil
	})
	content.WriteString(think.flush())
	if err != nil {
		return llmTurn{}, err
	}
	turn.Content = content.String()
	return turn, nil
}

// thinkFilter takes <think>…</think> out of streamed text, as thoughts;
// a tag may be split across chunks. write returns the text it passed on.
type thinkFilter struct {
	out     llmStream
	in      bool   // inside <think>
	pending string // the start of what may be a tag
}

func (f *thinkFilter) write(s string) string {
	s = f.pending + s
	f.pending = ""
	var passed strings.Builder
	for s != "" {
		tag := "<think>"
		if f.in {
			tag = "</think>"
		}
		if i := strings.Index(s, tag); i >= 0 {
			f.emit(s[:i], &passed)
			f.in = !f.in
			s = s[i+len(tag):]
			continue
		}
		// keep a tail that may start the tag
		keep := 0
		for n := min(len(tag)-1, len(s)); n > 0; n-- {
			if strings.HasSuffix(s, tag[:n]) {
				keep = n
				break
			}
		}
		f.emit(s[:len(s)-keep], &passed)
		f.pending = s[len(s)-keep:]
		break
	}
	return passed.String()
}

func (f *thinkFilter) emit(s string, passed *strings.Builder) {
	if s == "" {
		return
	}
	if f.in {
		f.out.thought(s)
		return
	}
	f.out.text(s)
	passed.WriteString(s)
}

// flush passes on what was held back at the end of the answer.
func (f *thinkFilter) flush() string {
	var passed strings.Builder
	f.emit(f.pending, &passed)
	f.pending = ""
	return passed.String()
}

// promptText joins the text blocks of a prompt.
func promptText(blocks []acp.ContentBlock) string {
	var s string
	for _, b := range blocks {
		if b.Text != nil {
			if s != "" {
				s += "\n\n"
			}
			s += b.Text.Text
		}
	}
	return s
}

// toolKind is the ACP kind of one of the session's tools.
func toolKind(tools []Tool, name string) acp.ToolKind {
	for _, t := range tools {
		if t.Name == name && t.Annotations.ReadOnly {
			return acp.ToolKindRead
		}
	}
	return acp.ToolKindOther
}
