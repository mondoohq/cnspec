// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package adapter

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// envCodexServers lists the MCP servers the fake's `mcp list` reports.
const envCodexServers = "ACP_FAKE_CODEX_SERVERS"

// envCodexOldAgents makes the fake refuse agents.enabled, as Codex before
// 0.145 does.
const envCodexOldAgents = "ACP_FAKE_CODEX_OLD_AGENTS"

// envCodexVersion is the version the fake reports instead of 0.174.0.
const envCodexVersion = "ACP_FAKE_CODEX_VERSION"

// fakeCodex stands in for `codex mcp list --json` and `codex app-server`, as
// codex-cli 0.174.0 speaks them. A prompt "block" waits for turn/interrupt;
// any other prompt streams a message, runs `echo hi` and writes out.txt, each
// after asking approval, then completes the turn.
func fakeCodex() {
	logLine("ARGV " + strings.Join(os.Args[1:], " "))
	logLine("ENV SCANNER_TOKEN_FILE=" + os.Getenv("SCANNER_TOKEN_FILE"))
	if os.Getenv(envCodexOldAgents) != "" && slices.Contains(os.Args, "agents.enabled=false") {
		// Measured: codex-cli 0.144.0.
		fmt.Fprintln(os.Stderr, "Error: failed to load configuration\n\nCaused by:\n    invalid type: boolean `false`, expected struct AgentRoleToml\n    in `agents`")
		os.Exit(1)
	}
	if len(os.Args) > 3 && os.Args[len(os.Args)-3] == "mcp" && os.Args[len(os.Args)-2] == "list" {
		list := []map[string]any{}
		for _, n := range strings.Split(os.Getenv(envCodexServers), ",") {
			if n != "" {
				list = append(list, map[string]any{"name": n, "enabled": true})
			}
		}
		_ = json.NewEncoder(os.Stdout).Encode(list)
		return
	}
	enc := json.NewEncoder(os.Stdout)
	lines := stdinLines()
	thread, turn := "01a24a1c-0000-7000-8000-000000000001", "turn-1"
	if os.Getenv(envFixture) != "" {
		thread, turn = "id-001", "id-002" // the recorded ids
	}
	notify := func(method string, params map[string]any) {
		_ = enc.Encode(map[string]any{"method": method, "params": params})
	}
	reqID := 0
	// ask sends an approval request and returns the decision.
	ask := func(method string, params map[string]any) string {
		reqID++
		_ = enc.Encode(map[string]any{"method": method, "id": reqID, "params": params})
		for m := range lines {
			if _, isReq := m["method"]; !isReq && m["id"] == float64(reqID) {
				r, _ := m["result"].(map[string]any)
				d, _ := r["decision"].(string)
				return d
			}
		}
		return ""
	}
	item := func(event string, it map[string]any) {
		notify(event, map[string]any{"threadId": thread, "turnId": turn, "item": it})
	}
	waitInterrupt := func() {
		for m := range lines {
			if m["method"] == "turn/interrupt" {
				_ = enc.Encode(map[string]any{"id": m["id"], "result": map[string]any{}})
				return
			}
		}
	}
	for m := range lines {
		method, _ := m["method"].(string)
		id := m["id"]
		if method == "thread/start" || method == "thread/resume" || method == "turn/start" {
			b, _ := json.Marshal(m["params"])
			logLine(method + " " + string(b))
		}
		switch method {
		case "initialize":
			_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{
				"userAgent": "mondoo-acp/" + cmp.Or(os.Getenv(envCodexVersion), "0.174.0") + " (Ubuntu 24.4.0; x86_64) linux (mondoo-acp; 1.0.0)"}})
		case "thread/start", "thread/resume":
			_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{"thread": map[string]any{"id": thread}}})
		case "turn/start":
			_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{"turn": map[string]any{"id": turn}}})
			if os.Getenv(envFixture) != "" {
				replay(fixtureLines(), nil, func(l string) bool { return strings.Contains(l, "item/agentMessage/delta") }, waitInterrupt)
				continue
			}
			notify("turn/started", map[string]any{"threadId": thread, "turn": map[string]any{"id": turn, "status": "inProgress"}})
			params := m["params"].(map[string]any)
			text := params["input"].([]any)[0].(map[string]any)["text"]
			if text == "block" {
				waitInterrupt()
				notify("turn/completed", map[string]any{"threadId": thread, "turn": map[string]any{"id": turn, "status": "interrupted"}})
				continue
			}
			item("item/started", map[string]any{"type": "agentMessage", "id": "m1", "text": ""})
			notify("item/agentMessage/delta", map[string]any{"threadId": thread, "turnId": turn, "itemId": "m1", "delta": "Work"})
			notify("item/agentMessage/delta", map[string]any{"threadId": thread, "turnId": turn, "itemId": "m1", "delta": "ing."})
			item("item/completed", map[string]any{"type": "agentMessage", "id": "m1", "text": "Working."})
			cmd := map[string]any{"type": "commandExecution", "id": "c1", "command": "/bin/zsh -lc 'echo hi'", "status": "inProgress"}
			item("item/started", cmd)
			d := ask("item/commandExecution/requestApproval", map[string]any{"threadId": thread, "turnId": turn, "itemId": "c1", "command": "/bin/zsh -lc 'echo hi'"})
			cmd["status"] = map[string]string{"accept": "completed"}[d]
			if cmd["status"] == "" {
				cmd["status"] = "declined"
			}
			item("item/completed", cmd)
			fc := map[string]any{"type": "fileChange", "id": "f1", "status": "inProgress",
				"changes": []any{map[string]any{"path": "out.txt", "diff": "x\n", "kind": map[string]any{"type": "add"}}}}
			item("item/started", fc)
			if ask("item/fileChange/requestApproval", map[string]any{"threadId": thread, "turnId": turn, "itemId": "f1"}) == "accept" {
				_ = os.WriteFile("out.txt", []byte("x\n"), 0o600)
				fc["status"] = "completed"
			} else {
				fc["status"] = "declined"
			}
			item("item/completed", fc)
			item("item/completed", map[string]any{"type": "agentMessage", "id": "m2", "text": "Done."})
			for range 2 { // two model calls
				notify("thread/tokenUsage/updated", map[string]any{"threadId": thread, "turnId": turn, "tokenUsage": map[string]any{
					"last":  map[string]any{"inputTokens": 100, "cachedInputTokens": 40, "cacheWriteInputTokens": 3, "outputTokens": 10, "reasoningOutputTokens": 4, "totalTokens": 110},
					"total": map[string]any{"inputTokens": 999, "cachedInputTokens": 0, "outputTokens": 999, "reasoningOutputTokens": 0, "totalTokens": 1998},
				}})
			}
			notify("turn/completed", map[string]any{"threadId": thread, "turn": map[string]any{"id": turn, "status": "completed"}})
		default:
			if id != nil {
				_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{}})
			}
		}
	}
}

func TestCodexGatedTurn(t *testing.T) {
	t.Setenv(envCodexServers, "node_repl,computer-use")
	s := serve(t, CodexCLI, Options{Tools: GatedTools})
	cwd := t.TempDir()
	id := s.newSession(t, cwd, nil, nil)
	resp := s.prompt(t, id, "fix it")
	s.client.assertComplete(t)
	assert.Equal(t, acp.StopReasonEndTurn, resp.StopReason)

	rec := s.recorded()
	assert.Contains(t, rec, "mcp list --json", "the user's servers are listed")
	for _, want := range []string{"app-server", "features.hooks=false", "features.plugins=false", "features.computer_use=false", "features.unified_exec_tty=false",
		"agents.enabled=false", "features.multi_agent=false", "features.multi_agent_v2=false",
		`web_search="disabled"`, "project_doc_max_bytes=0", `mcp_servers={"node_repl"={enabled=false},"computer-use"={enabled=false}}`,
		`"approvalPolicy":"untrusted"`, `"sandbox":"workspace-write"`} {
		assert.Contains(t, rec, want)
	}
	for _, unwanted := range []string{"features.shell_tool=false", "features.unified_exec=false", "developerInstructions", "outputSchema", "ephemeral", "history.persistence"} {
		assert.NotContains(t, rec, unwanted)
	}

	s.client.mu.Lock()
	asked := strings.Join(s.client.asked, ",")
	s.client.mu.Unlock()
	assert.Equal(t, "shell:execute,apply_patch:edit", asked, "the test client refuses commands and allows edits")
	assert.FileExists(t, filepath.Join(cwd, "out.txt"))
	assert.Equal(t, "Working.\n\nDone.", s.client.text(), "a streamed message is not repeated")
	status, starts := s.client.statuses()
	assert.Equal(t, acp.ToolCallStatusFailed, status["c1"])
	assert.Equal(t, acp.ToolCallStatusCompleted, status["f1"])
	var editPath string
	for _, st := range starts {
		if st.Kind == acp.ToolKindEdit && len(st.Locations) > 0 {
			editPath = st.Locations[0].Path
		}
	}
	assert.Equal(t, filepath.Join(cwd, "out.txt"), editPath, "the absolute path in the session's cwd")
	require.NotNil(t, resp.Usage)
	u := resp.Usage
	assert.Equal(t, []int64{114, 20, 80, 6, 8, 220}, []int64{u.InputTokens, u.OutputTokens, *u.CachedReadTokens, *u.CachedWriteTokens, *u.ThoughtTokens, u.TotalTokens},
		"two model calls added up, the cached input taken out of inputTokens")
	assert.Contains(t, resp.Meta, MetaRun)
}

// With no built-in tools, the shell is off and threads are read-only and
// never ask; the session's MCP servers are added and pre-approved, the
// user's are switched off.
func TestCodexMCPSession(t *testing.T) {
	t.Setenv(envCodexServers, "scanner,node_repl")
	s := serve(t, CodexCLI, Options{TrustMCP: true, Ephemeral: true})
	s.newSession(t, t.TempDir(), testServers(), nil)
	rec := s.recorded()
	for _, want := range []string{"features.shell_tool=false", "features.unified_exec=false", `history.persistence="none"`,
		"agents.enabled=false", "features.multi_agent=false", "features.multi_agent_v2=false",
		`mcp_servers={"node_repl"={enabled=false},"scanner"={command="/opt/scanner",args=["mcp"],env={},default_tools_approval_mode="approve",env_vars=["SCANNER_TOKEN_FILE"]}}`,
		"ENV SCANNER_TOKEN_FILE=/run/private/token",
		`"approvalPolicy":"never"`, `"sandbox":"read-only"`, `"ephemeral":true`} {
		assert.Contains(t, rec, want)
	}
	assert.NotContains(t, rec, `"scanner"={enabled=false}`, "the session's own server stays on")
	assert.NotContains(t, rec, "shell_environment_policy", "no shell, no environment for it")
	assert.NotContains(t, strings.ReplaceAll(rec, "ENV SCANNER_TOKEN_FILE=/run/private/token", ""), "/run/private/token", "the server's environment stays off the command line")

	// The shell's commands do not inherit the server's environment.
	s = serve(t, CodexCLI, Options{Tools: GatedTools, TrustMCP: true})
	s.newSession(t, t.TempDir(), testServers(), nil)
	assert.Contains(t, s.recorded(), `shell_environment_policy={set={"SCANNER_TOKEN_FILE"=""}}`)

	// Codex cannot ask before an MCP tool call: untrusted servers are refused.
	s = serve(t, CodexCLI, Options{})
	_, err := s.conn.NewSession(context.Background(), acp.NewSessionRequest{Cwd: t.TempDir(), McpServers: testServers()})
	assert.ErrorContains(t, err, "trusted")

	// Servers whose names a -c key cannot hold are switched off all the same.
	t.Setenv(envCodexServers, `my.server,sp ace,q"uote,back\slash,e=q`)
	s = serve(t, CodexCLI, Options{})
	s.newSession(t, t.TempDir(), nil, nil)
	assert.Contains(t, s.recorded(),
		`mcp_servers={"my.server"={enabled=false},"sp ace"={enabled=false},"q\"uote"={enabled=false},"back\\slash"={enabled=false},"e=q"={enabled=false}}`)
}

// Codex before 0.145 does not start with agents.enabled: the session goes on
// without it, and with every other override.
func TestCodexOldAgents(t *testing.T) {
	t.Setenv(envCodexOldAgents, "1")
	t.Setenv(envCodexServers, "node_repl")
	s := serve(t, CodexCLI, Options{})
	s.newSession(t, t.TempDir(), nil, nil)
	var server string
	for l := range strings.Lines(s.recorded()) {
		if strings.HasPrefix(l, "ARGV app-server ") {
			server = l
		}
	}
	assert.NotContains(t, server, "agents.enabled")
	for _, want := range []string{"features.multi_agent=false", "features.multi_agent_v2=false", "features.shell_tool=false", `"node_repl"={enabled=false}`} {
		assert.Contains(t, server, want)
	}
}

// serverArgs' override is one inline table, which codex-cli 0.174.0 merges
// into its configuration key by key: `codex -c '<override>' mcp list --json`
// lists each of the user's servers with enabled false and the session's
// server as given, whatever their names hold.
func TestCodexServerArgs(t *testing.T) {
	assert.Nil(t, serverArgs(nil, nil, nil), "no override without servers")

	session := []acp.McpServerStdio{{
		Name:    "my.srv",
		Command: "/bin/echo",
		Args:    []string{"x y", `z"w`, "tab\there", "line\nbreak\u2028"},
		Env:     []acp.EnvVariable{{Name: "K", Value: "<v&>"}},
	}}
	got := serverArgs(session, []string{"a.b", "my.srv", "plain"}, nil)
	require.Len(t, got, 2)
	assert.Equal(t, "-c", got[0])
	assert.Equal(t, `mcp_servers={"a.b"={enabled=false},"plain"={enabled=false},`+
		`"my.srv"={command="/bin/echo",args=["x y","z\"w","tab\there","line\nbreak\u2028"],env={"K"="<v&>"},default_tools_approval_mode="approve"}}`, got[1])

	assert.Equal(t, `"a\tb\n\u0000\u2028`+"\ufffd"+`"`, tomlString("a\tb\n\x00\u2028\xff"), "TOML escapes; invalid UTF-8 replaced")
}

// A server's variable goes through Codex's environment, unless that would
// change what Codex or another server sees.
func TestCodexPassEnv(t *testing.T) {
	server := func(kv ...string) acp.McpServerStdio {
		var s acp.McpServerStdio
		for i := 0; i < len(kv); i += 2 {
			s.Env = append(s.Env, acp.EnvVariable{Name: kv[i], Value: kv[i+1]})
		}
		return s
	}
	servers := []acp.McpServerStdio{
		server("TOKEN", "t", "SHARED", "same", "MODE", "a", "PATH", "/srv/bin", "LANG", "C", "Key", "1"),
		server("SHARED", "same", "MODE", "b", "CODEX_HOME", "/x", "https_proxy", "http://p", "KEY", "2"),
	}
	assert.Equal(t, map[string]string{"TOKEN": "t", "SHARED": "same", "LANG": "C"},
		passEnv(servers, []string{"PATH=/bin", "LANG=C"}))
	assert.Empty(t, passEnv(nil, []string{"PATH=/bin"}))
}

// The commands Codex runs do not get the variables added for a server, and
// keep the ones they had before.
func TestCodexSetPassEnv(t *testing.T) {
	for _, tc := range []struct {
		tools Tools
		pass  map[string]string
		args  []string
	}{
		{GatedTools, map[string]string{"TOKEN": "t", "PATH": "/bin"}, []string{"codex", "-c", `shell_environment_policy={set={"TOKEN"=""}}`}},
		{GatedTools, map[string]string{"PATH": "/bin"}, []string{"codex"}},
		{NoTools, map[string]string{"TOKEN": "t"}, []string{"codex"}},
	} {
		cmd := &exec.Cmd{Args: []string{"codex"}, Env: []string{"PATH=/bin"}}
		(&Codex{opts: Options{Tools: tc.tools}}).setPassEnv(cmd, tc.pass)
		assert.Equal(t, tc.args, cmd.Args)
		assert.Contains(t, cmd.Env, "PATH=/bin")
		if tc.pass["TOKEN"] != "" {
			assert.Contains(t, cmd.Env, "TOKEN=t")
		}
	}
}

// A permission request names all an approval covers: the host of a
// connection, the directory and reason of a command, and the directory a file
// change opens for later ones. One that names nothing is refused unasked.
func TestCodexApprovalScope(t *testing.T) {
	for _, tc := range []struct {
		name, method, params string
		title, input         string // empty: refused without a question
		locations            []string
	}{
		{"command", "item/commandExecution/requestApproval", `{"itemId":"c1","kind":"command","command":"make","cwd":"/src","reason":"needs the cache"}`,
			"make", `{"command":"make","cwd":"/src","reason":"needs the cache"}`, nil},
		{"the item's command", "item/commandExecution/requestApproval", `{"itemId":"known"}`, "go test", `{"command":"go test"}`, nil},
		{"network", "item/commandExecution/requestApproval", `{"itemId":"c1","command":"./build.sh","networkApprovalContext":{"host":"example.com","protocol":"https"}}`,
			"Connect to example.com: ./build.sh", `{"command":"./build.sh","network":{"host":"example.com","protocol":"https"}}`, nil},
		{"network without a command", "item/commandExecution/requestApproval", `{"itemId":"c1","networkApprovalContext":{"host":"example.com","protocol":"https"}}`,
			"Connect to example.com", `{"command":"","network":{"host":"example.com","protocol":"https"}}`, nil},
		{"stdin", "item/commandExecution/requestApproval", `{"itemId":"c1","kind":"writeStdin","command":"python3"}`,
			"Type into: python3", `{"command":"python3","kind":"writeStdin"}`, nil},
		{"nothing named", "item/commandExecution/requestApproval", `{"itemId":"c1"}`, "", "", nil},
		{"no host", "item/commandExecution/requestApproval", `{"itemId":"c1","command":"x","networkApprovalContext":{}}`, "", "", nil},
		{"unknown kind", "item/commandExecution/requestApproval", `{"itemId":"c1","command":"x","kind":"other"}`, "", "", nil},
		{"file change", "item/fileChange/requestApproval", `{"itemId":"edit","grantRoot":"/data","reason":"more to write"}`,
			"Edit /src/a.txt, and allow changes under /data",
			`{"changes":[{"path":"/src/a.txt","diff":"","kind":{"type":"","move_path":""}}],"reason":"more to write","grantRoot":"/data"}`, []string{"/src/a.txt", "/data"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && tc.locations != nil {
				t.Skip("the paths are not absolute on Windows")
			}
			var edit codexItem
			require.NoError(t, json.Unmarshal([]byte(`{"type":"fileChange","changes":[{"path":"/src/a.txt"}]}`), &edit))
			c := NewCodex(Options{Tools: GatedTools})
			client := &askClient{}
			c.SetClient(client)
			s := &codexSession{owner: c, life: context.Background(), cwd: "/src",
				items: map[string]codexItem{"known": {Type: "commandExecution", Command: "go test"}, "edit": edit}}
			var p codexApproval
			require.NoError(t, json.Unmarshal([]byte(tc.params), &p))
			allowed := false
			if tc.method == "item/fileChange/requestApproval" {
				allowed = s.askFileChange(p)
			} else {
				allowed = s.askCommand(p)
			}
			assert.Equal(t, tc.title != "", allowed)
			if tc.title == "" {
				assert.Empty(t, client.calls)
				return
			}
			require.Len(t, client.calls, 1)
			title, _ := client.calls[0].Title.Value()
			raw, _ := client.calls[0].RawInput.Value()
			assert.Equal(t, tc.title, title)
			assert.JSONEq(t, tc.input, string(raw))
			var paths []string
			locs, _ := client.calls[0].Locations.Value()
			for _, l := range locs {
				paths = append(paths, l.Path)
			}
			assert.Equal(t, tc.locations, paths)
		})
	}
}

// askClient allows every call and keeps what it was asked.
type askClient struct {
	testClient
	calls []acp.ToolCallUpdate
}

func (c *askClient) RequestPermission(_ context.Context, p acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
	c.calls = append(c.calls, p.ToolCall)
	return acp.RequestPermissionResponse{Outcome: acp.NewRequestPermissionOutcomeSelected(p.Options[0].OptionId)}, nil
}

func TestCheckGatedVersion(t *testing.T) {
	for _, tc := range []struct {
		name, userAgent, err string
	}{
		// Measured: codex-cli 0.140.0 to 0.174.0, Linux, 2026-12-24.
		{"0.140", "cnspec/0.140.0 (Ubuntu 24.4.0; x86_64) linux (cnspec; 14.1.0)", "codex 0.140.0 is too old"},
		{"0.153", "cnspec/0.153.0 (Ubuntu 24.4.0; x86_64) linux (cnspec; 14.1.0)", "codex 0.153.0 is too old"},
		{"0.154", "cnspec/0.154.0 (Ubuntu 24.4.0; x86_64) linux (cnspec; 14.1.0)", ""},
		{"0.174", "cnspec/0.174.0 (Ubuntu 24.4.0; x86_64) linux (cnspec; 14.1.0)", ""},
		{"a version in the client's name", "my app/9.9.9/0.153.0 (Ubuntu 24.4.0; x86_64) linux (my app/9.9.9; 14.1.0)", "codex 0.153.0 is too old"},
		// Synthetic: not seen with a release.
		{"prerelease of the minimum", "cnspec/0.154.0-alpha.1 (Ubuntu 24.4.0; x86_64) linux", "too old"},
		{"newer major", "cnspec/1.0.0 (Mac OS 26.1.0; arm64) unknown", ""},
		{"no version", "cnspec (Ubuntu 24.4.0; x86_64) linux (x/0.174.0 (y))", "cannot read the codex version"},
		{"empty", "", "cannot read the codex version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkGatedVersion(tc.userAgent)
			if tc.err == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tc.err)
		})
	}
}

// A Codex too old for GatedTools gets no thread; without tools it still runs.
func TestCodexGatedMinimum(t *testing.T) {
	t.Setenv(envCodexVersion, "0.153.0")
	s := serve(t, CodexCLI, Options{Tools: GatedTools})
	_, err := s.conn.NewSession(context.Background(), acp.NewSessionRequest{Cwd: t.TempDir(), McpServers: []acp.McpServer{}})
	assert.ErrorContains(t, err, "need codex 0.154.0 or newer")
	_, err = s.conn.ResumeSession(context.Background(), acp.ResumeSessionRequest{SessionId: "01a24a1c-0000-7000-8000-000000000001", Cwd: t.TempDir()})
	assert.ErrorContains(t, err, "need codex 0.154.0 or newer")
	rec := s.recorded()
	assert.NotContains(t, rec, "thread/start {")
	assert.NotContains(t, rec, "thread/resume {")

	s = serve(t, CodexCLI, Options{})
	s.newSession(t, t.TempDir(), nil, nil)
}

func TestCodexAgentDefinition(t *testing.T) {
	s := serve(t, CodexCLI, Options{Tools: GatedTools})
	cwd := t.TempDir()
	def := json.RawMessage(`{"name":"reviewer","prompt":"You review code.","model":"gpt-5.5","outputSchema":{"type":"object"}}`)
	id := s.newSession(t, cwd, nil, acp.Meta{MetaAgent: def})
	s.prompt(t, id, "review")
	rec := s.recorded()
	for _, want := range []string{`"developerInstructions":"You review code."`, `"model":"gpt-5.5"`, `"outputSchema":{"type":"object"}`} {
		assert.Contains(t, rec, want)
	}
	_, err := s.conn.NewSession(context.Background(), acp.NewSessionRequest{Cwd: cwd, McpServers: []acp.McpServer{}, Meta: acp.Meta{MetaAgent: json.RawMessage(`{"name":"x"}`)}})
	assert.Error(t, err, "a definition without a prompt")
}

func TestCodexResumeAndCancel(t *testing.T) {
	s := serve(t, CodexCLI, Options{Tools: GatedTools})
	cwd := t.TempDir()
	const id = "01a24a1c-0000-7000-8000-000000000001"
	_, err := s.conn.ResumeSession(context.Background(), acp.ResumeSessionRequest{SessionId: id, Cwd: cwd})
	require.NoError(t, err)
	assert.Contains(t, s.recorded(), `thread/resume {`)
	done := make(chan acp.PromptResponse, 1)
	go func() {
		resp, _ := s.conn.Prompt(context.Background(), acp.PromptRequest{SessionId: id, Prompt: []acp.ContentBlock{acp.TextBlock("block")}})
		done <- resp
	}()
	time.Sleep(300 * time.Millisecond)
	require.NoError(t, s.conn.Cancel(context.Background(), acp.CancelNotification{SessionId: id}))
	select {
	case resp := <-done:
		assert.Equal(t, acp.StopReasonCancelled, resp.StopReason)
	case <-time.After(10 * time.Second):
		t.Fatal("the turn did not end after session/cancel")
	}
}

func TestCodexTranscripts(t *testing.T) {
	run := func(name string, cancel bool) (*served, acp.PromptResponse) {
		t.Setenv(envFixture, fixturePath(t, name))
		s := serve(t, CodexCLI, Options{TrustMCP: true, Ephemeral: true})
		id := s.newSession(t, t.TempDir(), nil, nil)
		if !cancel {
			return s, s.prompt(t, id, "go")
		}
		done := make(chan acp.PromptResponse, 1)
		go func() { done <- s.prompt(t, id, "go") }()
		require.Eventually(t, func() bool { return s.client.text() != "" }, 10*time.Second, 10*time.Millisecond)
		require.NoError(t, s.conn.Cancel(context.Background(), acp.CancelNotification{SessionId: id}))
		return s, <-done
	}

	s, resp := run("codex-text.jsonl", false)
	assert.Equal(t, acp.StopReasonEndTurn, resp.StopReason)
	assert.Equal(t, "ok", s.client.text())

	s, resp = run("codex-tool.jsonl", false)
	assert.Equal(t, acp.StopReasonEndTurn, resp.StopReason)
	assert.Contains(t, s.client.text(), "ok")
	assert.Equal(t, "ok", strings.TrimSpace(s.client.lastMessage(t)), "the answer, apart from the commentary before the tool call")
	status, starts := s.client.statuses()
	require.Len(t, starts, 1)
	assert.Equal(t, "cnspec: search", starts[0].Title)
	assert.JSONEq(t, `{"query":"kubernetes"}`, string(starts[0].RawInput))
	assert.Equal(t, acp.ToolCallStatusCompleted, status[starts[0].ToolCallId])

	_, resp = run("codex-cancel.jsonl", true)
	assert.Equal(t, acp.StopReasonCancelled, resp.StopReason)
}
