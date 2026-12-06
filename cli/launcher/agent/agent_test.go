// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/forms"
)

// fakeAgent is a native ACP agent in this process: it streams a message,
// calls a tool, asks for permission and, when asked to wait, runs until
// cancelled.
type fakeAgent struct {
	conn      *acp.AgentSideConnection
	mu        sync.Mutex
	init      acp.InitializeRequest
	session   acp.NewSessionRequest
	prompts   []string
	permitted []acp.RequestPermissionOutcome
	cancel    chan struct{}
}

func (a *fakeAgent) Initialize(_ context.Context, req acp.InitializeRequest) (acp.InitializeResponse, error) {
	a.init = req
	return acp.InitializeResponse{ProtocolVersion: acp.ProtocolVersionNumber, AuthMethods: []acp.AuthMethod{}}, nil
}

func (a *fakeAgent) NewSession(_ context.Context, req acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	a.session = req
	return acp.NewSessionResponse{SessionId: "s1"}, nil
}

func (a *fakeAgent) Prompt(ctx context.Context, req acp.PromptRequest) (acp.PromptResponse, error) {
	text := promptText(req.Prompt)
	a.mu.Lock()
	a.prompts = append(a.prompts, text)
	a.mu.Unlock()
	send := func(u acp.SessionUpdate) {
		_ = a.conn.SessionUpdate(ctx, acp.SessionNotification{SessionId: req.SessionId, Update: u})
	}
	send(acp.UpdateAgentThoughtText("thinking"))
	send(acp.UpdateAgentMessageText("Hello "))
	send(acp.StartToolCall("t1", "cnspec: search", acp.WithStartKind(acp.ToolKindSearch)))
	send(acp.UpdateToolCall("t1", acp.WithUpdateStatus(acp.ToolCallStatusCompleted)))
	resp, err := a.conn.RequestPermission(ctx, acp.RequestPermissionRequest{
		SessionId: req.SessionId,
		ToolCall:  acp.ToolCallUpdate{ToolCallId: "t2", Title: acp.PatchSet("read a file")},
		Options: []acp.PermissionOption{
			{OptionId: "yes", Name: "Allow", Kind: acp.PermissionOptionKindAllowOnce},
			{OptionId: "no", Name: "Reject", Kind: acp.PermissionOptionKindRejectOnce},
		},
	})
	if err != nil {
		return acp.PromptResponse{}, err
	}
	a.mu.Lock()
	a.permitted = append(a.permitted, resp.Outcome)
	a.mu.Unlock()
	send(acp.UpdateAgentMessageText("world"))
	if strings.Contains(text, "wait") {
		select {
		case <-a.cancel:
			return acp.PromptResponse{StopReason: acp.StopReasonCancelled}, nil
		case <-time.After(10 * time.Second):
		}
	}
	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
}

func (a *fakeAgent) Cancel(context.Context, acp.CancelNotification) error {
	close(a.cancel)
	return nil
}

func (a *fakeAgent) Authenticate(context.Context, acp.AuthenticateRequest) (acp.AuthenticateResponse, error) {
	return acp.AuthenticateResponse{}, nil
}
func (a *fakeAgent) Logout(context.Context, acp.LogoutRequest) (acp.LogoutResponse, error) {
	return acp.LogoutResponse{}, nil
}
func (a *fakeAgent) CloseSession(context.Context, acp.CloseSessionRequest) (acp.CloseSessionResponse, error) {
	return acp.CloseSessionResponse{}, nil
}
func (a *fakeAgent) DeleteSession(context.Context, acp.DeleteSessionRequest) (acp.DeleteSessionResponse, error) {
	return acp.DeleteSessionResponse{}, nil
}
func (a *fakeAgent) ListSessions(context.Context, acp.ListSessionsRequest) (acp.ListSessionsResponse, error) {
	return acp.ListSessionsResponse{}, nil
}
func (a *fakeAgent) ResumeSession(context.Context, acp.ResumeSessionRequest) (acp.ResumeSessionResponse, error) {
	return acp.ResumeSessionResponse{}, nil
}
func (a *fakeAgent) SetSessionConfigOption(context.Context, acp.SetSessionConfigOptionRequest) (acp.SetSessionConfigOptionResponse, error) {
	return acp.SetSessionConfigOptionResponse{}, nil
}
func (a *fakeAgent) SetSessionMode(context.Context, acp.SetSessionModeRequest) (acp.SetSessionModeResponse, error) {
	return acp.SetSessionModeResponse{}, nil
}

// fakeOpener connects the client to a fakeAgent over in-memory pipes.
func fakeOpener(a *fakeAgent) Opener {
	return func(_ Found, _ string, sink Sink) (Agent, error) {
		toAgentR, toAgentW := io.Pipe()
		toClientR, toClientW := io.Pipe()
		a.conn = acp.NewAgentSideConnection(a, toClientW, toAgentR)
		return connectNative(toAgentW, toClientR, sink), nil
	}
}

// drain collects events until the turn ends, answering permission requests.
func drain(t *testing.T, s *Session, allow bool) ([]any, TurnDoneEvent) {
	var evs []any
	for {
		select {
		case ev := <-s.Events():
			evs = append(evs, ev)
			switch e := ev.(type) {
			case PermissionEvent:
				id := acp.PermissionOptionId("")
				if allow {
					id, _ = AllowOnce(e.Request.Options)
				}
				e.Reply <- id
			case TurnDoneEvent:
				return evs, e
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the turn did not end")
		}
	}
}

func messageText(evs []any) string {
	var b strings.Builder
	for _, ev := range evs {
		if u, ok := ev.(UpdateEvent); ok && u.Update.AgentMessageChunk != nil && u.Update.AgentMessageChunk.Content.Text != nil {
			b.WriteString(u.Update.AgentMessageChunk.Content.Text.Text)
		}
	}
	return b.String()
}

func TestSessionWithFakeAgent(t *testing.T) {
	a := &fakeAgent{cancel: make(chan struct{})}
	tools := StdioServer{Name: "cnspec", Command: "/bin/cnspec", Args: []string{BridgeCommand}, Env: map[string]string{EnvTokenFile: "/d/token"}}
	s, err := Start(context.Background(), fakeOpener(a), Found{Spec: Spec{Name: "Fake"}}, "/d", tools)
	require.NoError(t, err)
	defer s.Close()

	// cnspec offers no file system and no terminal, and passes its tools.
	assert.False(t, a.init.ClientCapabilities.Fs.ReadTextFile)
	assert.False(t, a.init.ClientCapabilities.Fs.WriteTextFile)
	assert.False(t, a.init.ClientCapabilities.Terminal)
	assert.Equal(t, "/d/work", a.session.Cwd, "an empty directory: no project config applies")
	require.Len(t, a.session.McpServers, 1)
	require.NotNil(t, a.session.McpServers[0].Stdio)
	assert.Equal(t, []string{BridgeCommand}, a.session.McpServers[0].Stdio.Args)
	assert.Equal(t, []acp.EnvVariable{{Name: EnvTokenFile, Value: "/d/token"}}, a.session.McpServers[0].Stdio.Env)

	s.Prompt("scan my cluster")
	evs, done := drain(t, s, false)
	require.NoError(t, done.Err)
	assert.Equal(t, acp.StopReasonEndTurn, done.Stop)
	assert.Equal(t, "Hello world", messageText(evs))
	require.Len(t, a.prompts, 1)
	assert.True(t, strings.HasPrefix(a.prompts[0], Instructions(false)), "the first prompt carries the instructions")
	assert.True(t, strings.HasSuffix(a.prompts[0], "scan my cluster"))
	require.NotNil(t, a.permitted[0].Selected)
	assert.Equal(t, acp.PermissionOptionId("no"), a.permitted[0].Selected.OptionId, "rejected unless allowed")

	var sawTool bool
	for _, ev := range evs {
		if u, ok := ev.(UpdateEvent); ok && u.Update.ToolCall != nil {
			sawTool = true
		}
	}
	assert.True(t, sawTool)

	// a follow-up is the bare text; then cancel a running turn
	s.Prompt("now wait")
	go func() {
		time.Sleep(100 * time.Millisecond)
		s.Cancel()
	}()
	_, done = drain(t, s, true)
	assert.Equal(t, acp.StopReasonCancelled, done.Stop)
	assert.Equal(t, "now wait", a.prompts[1])
	assert.Equal(t, acp.PermissionOptionId("yes"), a.permitted[1].Selected.OptionId)
}

// replay feeds a recorded transcript through a mapper.
func replay(t *testing.T, name string, line func([]byte) ([]acp.SessionUpdate, bool)) (string, []acp.SessionUpdate, int) {
	f, err := os.Open(filepath.Join("testdata", name))
	require.NoError(t, err)
	defer f.Close()
	var text strings.Builder
	var all []acp.SessionUpdate
	ends := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		us, end := line(sc.Bytes())
		for _, u := range us {
			if u.AgentMessageChunk != nil && u.AgentMessageChunk.Content.Text != nil {
				text.WriteString(u.AgentMessageChunk.Content.Text.Text)
			}
		}
		all = append(all, us...)
		if end {
			ends++
		}
	}
	return text.String(), all, ends
}

func TestClaudeMapping(t *testing.T) {
	run := func(name string) (string, []acp.SessionUpdate, []turnEnd) {
		m := &claudeMapper{}
		var ends []turnEnd
		text, us, _ := replay(t, name, func(b []byte) ([]acp.SessionUpdate, bool) {
			us, end := m.line(b)
			if end != nil {
				ends = append(ends, *end)
			}
			return us, end != nil
		})
		return text, us, ends
	}

	text, _, ends := run("claude-text.jsonl")
	assert.Equal(t, "ok", strings.TrimSpace(text))
	require.Len(t, ends, 1)
	assert.Equal(t, acp.StopReasonEndTurn, ends[0].stop)
	assert.NoError(t, ends[0].err)

	text, us, ends := run("claude-tool.jsonl")
	assert.Contains(t, text, "ok")
	var start *acp.SessionUpdateToolCall
	var statuses []acp.ToolCallStatus
	for _, u := range us {
		if u.ToolCall != nil {
			start = u.ToolCall
		}
		if u.ToolCallUpdate != nil {
			if st, ok := u.ToolCallUpdate.Status.Value(); ok {
				statuses = append(statuses, st)
			}
		}
	}
	require.NotNil(t, start)
	assert.Equal(t, "cnspec: search", start.Title)
	assert.Equal(t, acp.ToolKindSearch, start.Kind)
	assert.Equal(t, []acp.ToolCallStatus{acp.ToolCallStatusInProgress, acp.ToolCallStatusCompleted}, statuses)
	require.Len(t, ends, 1)
	assert.Equal(t, acp.StopReasonEndTurn, ends[0].stop)

	_, _, ends = run("claude-cancel.jsonl")
	require.Len(t, ends, 1)
	assert.Equal(t, acp.StopReasonCancelled, ends[0].stop)
	assert.NoError(t, ends[0].err)
}

func TestCodexMapping(t *testing.T) {
	run := func(name string) (string, []acp.SessionUpdate, []turnEnd) {
		var ends []turnEnd
		text, us, _ := replay(t, name, func(b []byte) ([]acp.SessionUpdate, bool) {
			var msg codexMessage
			require.NoError(t, json.Unmarshal(b, &msg))
			us, end := codexMapper{}.notification(msg.Method, msg.Params)
			if end != nil {
				ends = append(ends, *end)
			}
			return us, end != nil
		})
		return text, us, ends
	}

	text, _, ends := run("codex-text.jsonl")
	assert.Equal(t, "ok", strings.TrimSpace(text))
	require.Len(t, ends, 1)
	assert.Equal(t, acp.StopReasonEndTurn, ends[0].stop)

	text, us, ends := run("codex-tool.jsonl")
	assert.Contains(t, text, "ok")
	var start *acp.SessionUpdateToolCall
	var done acp.ToolCallStatus
	for _, u := range us {
		if u.ToolCall != nil {
			start = u.ToolCall
		}
		if u.ToolCallUpdate != nil {
			done, _ = u.ToolCallUpdate.Status.Value()
		}
	}
	require.NotNil(t, start)
	assert.Equal(t, "cnspec: search", start.Title)
	assert.JSONEq(t, `{"query":"kubernetes"}`, string(start.RawInput))
	assert.Equal(t, acp.ToolCallStatusCompleted, done)
	require.Len(t, ends, 1)

	_, _, ends = run("codex-cancel.jsonl")
	require.Len(t, ends, 1)
	assert.Equal(t, acp.StopReasonCancelled, ends[0].stop)
}

func TestAdapterArgs(t *testing.T) {
	servers := []acp.McpServer{{Stdio: &acp.McpServerStdio{
		Name: "cnspec", Command: "/opt/cnspec", Args: []string{BridgeCommand},
		Env: []acp.EnvVariable{{Name: EnvSocket, Value: "/tmp/s"}, {Name: EnvTokenFile, Value: "/tmp/token"}},
	}}}

	dir := t.TempDir()
	args, err := claudeArgs("u-1", dir, servers)
	require.NoError(t, err)
	at := func(flag string) string {
		for i, a := range args {
			if a == flag && i+1 < len(args) {
				return args[i+1]
			}
		}
		return "<missing>"
	}
	assert.Equal(t, "", at("--tools"), "no built-in tools")
	assert.Equal(t, "mcp__cnspec", at("--allowedTools"))
	assert.Equal(t, "dontAsk", at("--permission-mode"))
	assert.Equal(t, "u-1", at("--session-id"))
	assert.Contains(t, args, "--strict-mcp-config")
	assert.Contains(t, args, "--no-session-persistence")
	assert.Contains(t, args, "--restricted", "no user or project settings, no hooks")
	// the MCP config is a private file, not an argument other processes see
	path := at("--mcp-config")
	assert.Equal(t, dir, filepath.Dir(path))
	fi, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.JSONEq(t, `{"mcpServers":{"cnspec":{"type":"stdio","command":"/opt/cnspec","args":["`+BridgeCommand+`"],
		"env":{"`+EnvSocket+`":"/tmp/s","`+EnvTokenFile+`":"/tmp/token"}}}}`, string(data))

	cargs, err := codexArgs(servers, []string{"cnspec", "node_repl", "computer-use"})
	require.NoError(t, err)
	assert.Equal(t, "app-server", cargs[0])
	joined := strings.Join(cargs, " ")
	for _, f := range []string{"shell_tool", "unified_exec", "browser_use", "computer_use", "plugins", "hooks", "apps"} {
		assert.Contains(t, joined, "--disable "+f)
	}
	assert.Contains(t, cargs, `web_search="disabled"`)
	assert.Contains(t, cargs, `history.persistence="none"`)
	// every other MCP server Codex would load is turned off
	assert.Contains(t, cargs, `mcp_servers.node_repl.enabled=false`)
	assert.Contains(t, cargs, `mcp_servers.computer-use.enabled=false`)
	assert.NotContains(t, cargs, `mcp_servers.cnspec.enabled=false`)
	assert.Contains(t, cargs, `mcp_servers.cnspec.command="/opt/cnspec"`)
	assert.Contains(t, cargs, `mcp_servers.cnspec.args=["`+BridgeCommand+`"]`)
	assert.Contains(t, cargs, `mcp_servers.cnspec.env={"`+EnvSocket+`"="/tmp/s","`+EnvTokenFile+`"="/tmp/token"}`)
	assert.Contains(t, cargs, `mcp_servers.cnspec.default_tools_approval_mode="approve"`)
	assert.NotContains(t, joined, "abc", "no token on the command line")

	// a server -c cannot name cannot be turned off: Codex does not start
	_, err = codexArgs(servers, []string{"my.server"})
	assert.Error(t, err)
}

// Gemini CLI runs with system settings that leave only cnspec's MCP server,
// and without extensions or workspace settings; opencode is not offered.
func TestGeminiRestricted(t *testing.T) {
	var gemini Spec
	for _, s := range Agents {
		if s.ID == "gemini" {
			gemini = s
		}
		if s.ID == "opencode" {
			assert.True(t, s.Soon, "opencode cannot be restricted reliably yet")
		}
	}
	assert.Equal(t, []string{"--acp", "--allowed-mcp-server-names", "cnspec", "-e", "none"}, gemini.Args)
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(WorkDir(dir), 0o700))
	cmd, err := command(Found{Spec: gemini, Path: "/bin/gemini"}, dir)
	require.NoError(t, err)
	assert.Equal(t, WorkDir(dir), cmd.Dir)
	settings := filepath.Join(dir, "gemini-settings.json")
	assert.Contains(t, cmd.Env, "GEMINI_CLI_SYSTEM_SETTINGS_PATH="+settings)
	assert.Contains(t, cmd.Env, "GEMINI_CLI_TRUST_WORKSPACE=false")
	data, err := os.ReadFile(settings)
	require.NoError(t, err)
	var s struct {
		Tools struct{ Core []string }
		MCP   struct{ Allowed []string } `json:"mcp"`
	}
	require.NoError(t, json.Unmarshal(data, &s))
	assert.NotNil(t, s.Tools.Core)
	assert.Empty(t, s.Tools.Core, "no built-in tool")
	assert.Equal(t, []string{"cnspec"}, s.MCP.Allowed)

	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "opencode"), []byte("#!/bin/sh\n"), 0o755))
	assert.Empty(t, Detect(bin, ""), "opencode is coming soon")
}

func TestDetect(t *testing.T) {
	bin := t.TempDir()
	for _, name := range []string{"claude", "gemini", "not-an-agent"} {
		require.NoError(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755))
	}
	// not executable: ignored
	require.NoError(t, os.WriteFile(filepath.Join(bin, "codex"), []byte(""), 0o644))
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".gemini", "extensions", "secure-stack"), 0o755))

	found := Detect("relative/dir"+string(os.PathListSeparator)+bin, home)
	require.Len(t, found, 2)
	assert.Equal(t, "claude", found[0].ID, "in the order of Agents")
	assert.Equal(t, filepath.Join(bin, "claude"), found[0].Path)
	assert.Equal(t, adapterClaude, found[0].Adapter)
	assert.False(t, found[0].SkillsInstalled)
	assert.Equal(t, "gemini", found[1].ID)
	assert.Equal(t, "--acp", found[1].Args[0])
	assert.False(t, found[1].SkillsInstalled, "cnspec starts Gemini CLI without extensions")

	// Claude Code plugins from the Secure Stack marketplace count
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude", "plugins"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".claude", "plugins", "installed_plugins.json"),
		[]byte(`{"plugins":{"secure-cloud@secure-stack":[]}}`), 0o644))
	assert.True(t, Detect(bin, home)[0].SkillsInstalled)

	assert.Empty(t, Detect("", home))
}

func TestInstructions(t *testing.T) {
	in := Instructions(true)
	for _, want := range []string{"run MQL with query", "Never answer from memory", "An empty list means none", "call scan", "search:", "findings, query_details, policy_details", "show: put a check in the chat",
		"mql-compiler", "guide:", "version:", "close_cnspec", "Never ask for passwords", "secure-cloud", "no terminal"} {
		assert.Contains(t, in, want)
	}
	assert.Less(t, len(coreInstructions), 3<<10, "small models read it with every request")
	assert.NotContains(t, in, "github.com/mondoohq/secure-stack")
	assert.Contains(t, Instructions(false), "https://github.com/mondoohq/secure-stack")

	p := FirstPrompt("scan my AWS account\x1b[31m against CIS\x00", true)
	assert.True(t, strings.HasSuffix(p, "The user's request:\nscan my AWS account[31m against CIS"), "control characters are dropped")
	assert.Equal(t, "a\nb", Clean(" a\nb\x07 "))
}

func TestMCPTools(t *testing.T) {
	catalog := forms.Catalog(forms.Embedded())
	host := &fakeHost{report: mustReport(t)}
	srv := &MCPServer{Name: "cnspec", Version: "test", Tools: Tools(catalog, host)}
	ctx := context.Background()
	call := func(name, args string) (string, bool) {
		req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
		var resp struct {
			Result struct {
				Content []struct{ Text string }
				IsError bool
			}
		}
		require.NoError(t, json.Unmarshal(srv.Handle(ctx, []byte(req)), &resp))
		return resp.Result.Content[0].Text, resp.Result.IsError
	}

	// the protocol
	var init struct {
		Result struct{ ProtocolVersion string }
	}
	require.NoError(t, json.Unmarshal(srv.Handle(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)), &init))
	assert.Equal(t, mcpProtocolVersion, init.Result.ProtocolVersion)
	assert.Nil(t, srv.Handle(ctx, []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)))
	var list struct {
		Result struct{ Tools []Tool }
	}
	require.NoError(t, json.Unmarshal(srv.Handle(ctx, []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)), &list))
	assert.Len(t, list.Result.Tools, len(srv.Tools))

	out, isErr := call("search", `{"query":"kubernetes"}`)
	assert.False(t, isErr)
	assert.Contains(t, out, `"name":"k8s"`)
	_, isErr = call("search", `{"query":"zzzz-nothing"}`)
	assert.True(t, isErr)

	// scan opens the form; secrets, unknown fields and invalid values are
	// rejected and nothing is kept
	out, isErr = call("scan", `{"connector":"ssh","values":{"user_host":"admin@example.com","password":"hunter2"}}`)
	assert.True(t, isErr)
	assert.Contains(t, out, "secret")
	assert.Contains(t, out, "never in chat")
	assert.NotContains(t, out, "hunter2")
	out, isErr = call("scan", `{"connector":"ssh","values":{"no_such_field":"x"}}`)
	assert.True(t, isErr)
	assert.Contains(t, out, "no field")
	out, isErr = call("scan", `{"connector":"k8s","values":{"what_to_scan":"nonsense"}}`)
	assert.True(t, isErr)
	assert.Contains(t, out, "must be one of")
	out, isErr = call("scan", `{"connector":"ssh","values":{"sudo":"maybe"}}`)
	assert.True(t, isErr)
	assert.Contains(t, out, "true or false")
	_, isErr = call("scan", `{"connector":"nope"}`)
	assert.True(t, isErr)
	assert.Empty(t, host.proposals)

	out, isErr = call("scan", `{"connector":"kubernetes","values":{"context":"prod"},"reason":"CIS"}`)
	assert.False(t, isErr, out)
	assert.Contains(t, out, "Offered the k8s form")
	require.Len(t, host.proposals, 1)
	assert.Equal(t, "k8s", host.proposals[0].Connector.Name)
	assert.Equal(t, "CIS", host.proposals[0].Reason)
	assert.Equal(t, map[string]string{"cluster": "prod"}, host.proposals[0].Values, "values are keyed by label")
	// a required field may be missing: the user completes the form
	out, isErr = call("scan", `{"connector":"ssh","values":{"sudo":true}}`)
	assert.False(t, isErr, out)
	require.Len(t, host.proposals, 2)
	assert.Equal(t, "true", host.proposals[1].Values["sudo"])

	// close_cnspec asks the host
	out, isErr = call("close_cnspec", `{"reason":"done"}`)
	assert.False(t, isErr, out)
	assert.Equal(t, []string{"done"}, host.closed)
	host.closeErr = fmt.Errorf("the user is editing a scan form")
	out, isErr = call("close_cnspec", `{}`)
	assert.True(t, isErr)
	assert.Contains(t, out, "editing")

	// query hands the MQL to the host, which runs it where the user sees it
	out, isErr = call("query", `{"mql":"users { name shell }"}`)
	assert.False(t, isErr, out)
	assert.Equal(t, []string{"users { name shell }"}, host.queries)
	_, isErr = call("query", `{"mql":" "}`)
	assert.True(t, isErr)
	host.queryErr = fmt.Errorf("connect a target first (call scan or ask the user)")
	out, isErr = call("query", `{"mql":"users"}`)
	assert.True(t, isErr)
	assert.Contains(t, out, "connect a target first")

	// results: see results_test.go
	out, isErr = call("findings", `{"action":"summary"}`)
	assert.False(t, isErr, out)
	assert.Contains(t, out, `"asset":"ubuntu:24.04"`)
}

func TestBridge(t *testing.T) {
	srv := &MCPServer{Name: "cnspec", Version: "test"}
	ln, err := Listen(context.Background(), srv)
	require.NoError(t, err)
	defer ln.Close()
	fi, err := os.Stat(ln.socket)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	cfg := ln.Server("/bin/cnspec")
	assert.Equal(t, []string{BridgeCommand}, cfg.Args)

	// the token is in a private file, never in the bridge's environment
	tokenFile := cfg.Env[EnvTokenFile]
	fi, err = os.Stat(tokenFile)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	for _, v := range cfg.Env {
		assert.NotEqual(t, ln.token, v)
	}
	run := func(token string) string {
		f := filepath.Join(t.TempDir(), "token")
		require.NoError(t, os.WriteFile(f, []byte(token), 0o600))
		t.Setenv(EnvSocket, ln.socket)
		t.Setenv(EnvTokenFile, f)
		var out strings.Builder
		in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n")
		require.NoError(t, RunBridge(in, &out))
		return out.String()
	}
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":1,"result":{}}`, run(ln.token))
	assert.Empty(t, run("wrong"), "a bridge without the token gets nothing")
}

func TestFindingPrompt(t *testing.T) {
	f := Finding{
		Title: "Ensure SSH root login is disabled", MRN: "//policy/queries/ssh-root", Outcome: "FAIL",
		Severity: "high", Impact: 80, Asset: "web-1", Platform: "Ubuntu 24.04",
		Policies:    []string{"Linux Security", "CIS Ubuntu"},
		Result:      "sshd.config.params[PermitRootLogin] == \"no\"\n  actual: \"yes\"",
		Description: "Root login over SSH gives attackers a known account.",
		Audit:       "Run sshd -T | grep permitrootlogin",
		Remediation: "Set PermitRootLogin no in /etc/ssh/sshd_config and reload sshd.",
		MQL:         "sshd.config.params[\"PermitRootLogin\"] == \"no\"",
	}
	p := FindingPrompt(f, "")
	for _, want := range []string{
		"Check: Ensure SSH root login is disabled\n",
		"MRN: //policy/queries/ssh-root\n",
		"Result: FAIL (severity high, impact 80)\n",
		"Asset: web-1 (Ubuntu 24.04)\n",
		"Policies: Linux Security; CIS Ubuntu\n",
		"Failing resources:\n```\nsshd.config",
		"Description:\nRoot login",
		"Audit:\nRun sshd -T",
		"Remediation:\nSet PermitRootLogin",
		"MQL query:\n```mql\nsshd.config",
		"You cannot run commands",
	} {
		assert.Contains(t, p, want)
	}
	assert.True(t, strings.HasSuffix(p, "The user's question:\n"+DefaultQuestion))
	assert.NotContains(t, p, "Error:")

	p = FindingPrompt(Finding{Title: "t", Outcome: "PASS"}, " is this ok?\x1b ")
	assert.Equal(t, "is this ok?", p[strings.LastIndex(p, "\n")+1:])
	assert.NotContains(t, p, "Asset:")
	assert.Contains(t, p, "Result: PASS\n")

	// the agent gets it as the first message of a session
	a := &fakeAgent{cancel: make(chan struct{})}
	s, err := Start(context.Background(), fakeOpener(a), Found{Spec: Spec{Name: "Fake"}}, "/work", StdioServer{Name: "cnspec"})
	require.NoError(t, err)
	defer s.Close()
	s.Prompt(FindingPrompt(f, ""))
	_, done := drain(t, s, false)
	require.NoError(t, done.Err)
	require.Len(t, a.prompts, 1)
	assert.Contains(t, a.prompts[0], Instructions(false))
	assert.Contains(t, a.prompts[0], "Check: Ensure SSH root login is disabled")
	assert.True(t, strings.HasSuffix(a.prompts[0], DefaultQuestion))
}

// TestClaudeCommands maps the answer to the initialize control request, in
// the shape Claude Code sends it, to ACP's available commands.
func TestClaudeCommands(t *testing.T) {
	m := &claudeMapper{}
	line := `{"type":"control_response","response":{"subtype":"success","request_id":"` + claudeInitID + `","response":{` +
		`"commands":[{"name":"compact","description":"Clear conversation history but keep a summary in context","argumentHint":"<optional custom summarization instructions>"},` +
		`{"name":"review","description":"Review a pull request","argumentHint":""}],"models":[],"pid":1}}}`
	us, end := m.line([]byte(line))
	assert.Nil(t, end)
	require.Len(t, us, 1)
	require.NotNil(t, us[0].AvailableCommandsUpdate)
	cmds := us[0].AvailableCommandsUpdate.AvailableCommands
	require.Len(t, cmds, 2)
	assert.Equal(t, "compact", cmds[0].Name)
	require.NotNil(t, cmds[0].Input)
	assert.Equal(t, "<optional custom summarization instructions>", cmds[0].Input.Unstructured.Hint)
	assert.Equal(t, "review", cmds[1].Name)
	assert.Nil(t, cmds[1].Input)

	// an answer to another request, or an error, adds nothing
	us, _ = m.line([]byte(`{"type":"control_response","response":{"subtype":"success","request_id":"cnspec-1","response":{}}}`))
	assert.Empty(t, us)
	us, _ = m.line([]byte(`{"type":"control_response","response":{"subtype":"error","request_id":"` + claudeInitID + `","error":"no"}}`))
	assert.Empty(t, us)
}

// Once a session closes, the agent's events and permission requests no
// longer wait for a reader that is gone.
func TestClosedSessionDoesNotBlock(t *testing.T) {
	s := &Session{events: make(chan any), done: make(chan struct{})}
	upd := make(chan struct{})
	perm := make(chan acp.RequestPermissionResponse)
	go func() {
		_ = s.SessionUpdate(context.Background(), acp.SessionNotification{})
		close(upd)
	}()
	go func() {
		r, _ := s.RequestPermission(context.Background(), acp.RequestPermissionRequest{})
		perm <- r
	}()
	s.closed.Do(func() { close(s.done) })
	select {
	case <-upd:
	case <-time.After(time.Second):
		t.Fatal("SessionUpdate blocks after Close")
	}
	select {
	case r := <-perm:
		assert.NotNil(t, r.Outcome.Cancelled, "cancelled")
	case <-time.After(time.Second):
		t.Fatal("RequestPermission blocks after Close")
	}
}

// connectNative speaks ACP over the given streams, for an agent that is
// already running.
func connectNative(w io.Writer, r io.Reader, sink Sink) Agent {
	return &native{ClientSideConnection: acp.NewClientSideConnection(client{sink}, w, r), stderr: &tail{}}
}
