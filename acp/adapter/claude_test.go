// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeClaude stands in for one session of the claude CLI's stream-json
// control protocol, as claude 2.1.337 speaks it. It records its argv and the
// files it was given. A prompt "block" waits for an interrupt; "mcp" calls
// the scanner server's lookup tool and then Bash; any other prompt streams a
// message, runs `echo hi` and writes out.txt. Every tool call goes through
// the gate hook first (the fake refuses one the hook does not ask about),
// then can_use_tool.
func fakeClaude() {
	record := strings.Join(os.Args[1:], "\n")
	// The generated files are gone once the session closes: record them.
	for _, flag := range []string{"--agents", "--mcp-config"} {
		if f := argAfter(flag); f != "" {
			b, _ := os.ReadFile(f)
			st, _ := os.Stat(f)
			record += fmt.Sprintf("\nFILE %s %v %s", flag, st.Mode().Perm(), b)
		}
	}
	if dir := argAfter("--plugin-dir"); dir != "" {
		_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, _ error) error {
			if e != nil && !e.IsDir() {
				rel, _ := filepath.Rel(dir, p)
				record += "\nPLUGIN " + filepath.ToSlash(rel)
				if e.Name() == "SKILL.md" {
					b, _ := os.ReadFile(p)
					record += "\n" + string(b)
				}
			}
			return nil
		})
	}
	record += "\nMENTIONS_OFF " + os.Getenv("CLAUDE_CODE_DISABLE_FILE_MENTIONS")
	_ = os.WriteFile(os.Getenv(envRecord), []byte(record), 0o600)
	out := json.NewEncoder(os.Stdout)
	sid := argAfter("--session-id")
	if sid == "" {
		sid = argAfter("--resume")
	}
	lines := stdinLines()
	seq := 0
	var hookID string
	// request asks the adapter a control question and returns its answer.
	request := func(req map[string]any) map[string]any {
		seq++
		id := fmt.Sprintf("cli-%d", seq)
		_ = out.Encode(map[string]any{"type": "control_request", "request_id": id, "request": req})
		for m := range lines {
			if m["type"] == "control_response" {
				resp := m["response"].(map[string]any)
				if resp["request_id"] == id {
					r, _ := resp["response"].(map[string]any)
					return r
				}
			}
		}
		return nil
	}
	respond := func(m map[string]any, response map[string]any) {
		_ = out.Encode(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": m["request_id"], "response": response}})
	}
	waitInterrupt := func() {
		for m := range lines {
			if m["type"] == "control_request" && m["request"].(map[string]any)["subtype"] == "interrupt" {
				respond(m, map[string]any{})
				return
			}
		}
	}
	stream := func(msgID, text string) {
		_ = out.Encode(map[string]any{"type": "stream_event", "session_id": sid, "event": map[string]any{"type": "message_start", "message": map[string]any{"id": msgID}}})
		_ = out.Encode(map[string]any{"type": "stream_event", "session_id": sid, "event": map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": text}}})
	}
	assistant := func(msgID string, blocks ...map[string]any) {
		_ = out.Encode(map[string]any{"type": "assistant", "session_id": sid, "message": map[string]any{"id": msgID, "role": "assistant", "content": blocks}})
	}
	toolResult := func(id, text string, isErr bool) {
		_ = out.Encode(map[string]any{"type": "user", "session_id": sid, "message": map[string]any{"role": "user", "content": []map[string]any{
			{"type": "tool_result", "tool_use_id": id, "content": text, "is_error": isErr}}}})
	}
	gate := func(tool, id string, input map[string]any) (bool, string) {
		hook := request(map[string]any{"subtype": "hook_callback", "callback_id": hookID, "tool_use_id": id,
			"input": map[string]any{"hook_event_name": "PreToolUse", "tool_name": tool, "tool_input": input}})
		hso, _ := hook["hookSpecificOutput"].(map[string]any)
		if hso["permissionDecision"] != "ask" {
			return false, "hook did not ask"
		}
		perm := request(map[string]any{"subtype": "can_use_tool", "tool_name": tool, "input": input, "tool_use_id": id})
		return perm["behavior"] == "allow", fmt.Sprint(perm["message"])
	}
	call := func(msgID, id, tool string, input map[string]any, run func() string) {
		assistant(msgID, map[string]any{"type": "tool_use", "id": id, "name": tool, "input": input})
		ok, why := gate(tool, id, input)
		logLine(fmt.Sprintf("CALL %s %v", tool, ok))
		if ok {
			toolResult(id, run(), false)
		} else {
			toolResult(id, why, true)
		}
	}
	for m := range lines {
		switch m["type"] {
		case "control_request":
			req := m["request"].(map[string]any)
			if req["subtype"] == "initialize" {
				hookID = initHookID(req)
				respond(m, map[string]any{"commands": []any{
					map[string]any{"name": "compact", "description": "Summarize the conversation", "argumentHint": "<instructions>"},
					map[string]any{"name": "review", "description": "Review a pull request", "argumentHint": ""},
				}})
				continue
			}
			respond(m, map[string]any{})
		case "user":
			msg := m["message"].(map[string]any)
			if os.Getenv(envFixture) != "" {
				replay(fixtureLines(), nil, func(l string) bool { return strings.Contains(l, `"text_delta"`) }, waitInterrupt)
				continue
			}
			switch {
			case msg["content"] == "block":
				waitInterrupt()
				_ = out.Encode(map[string]any{"type": "result", "subtype": "error_during_execution", "is_error": true, "session_id": sid})
				continue
			case argAfter("--json-schema") != "":
				// An agent with an output schema answers through the
				// StructuredOutput tool, which the adapter allows itself.
				answer := map[string]any{"word": "hi"}
				assistant("s", map[string]any{"type": "tool_use", "id": "s1", "name": "StructuredOutput", "input": answer})
				if ok, why := gate("StructuredOutput", "s1", answer); !ok {
					_ = out.Encode(map[string]any{"type": "result", "subtype": "error_during_execution", "is_error": true, "result": "StructuredOutput refused: " + why, "session_id": sid})
					continue
				}
				toolResult("s1", "Structured output provided successfully", false)
				_ = out.Encode(map[string]any{"type": "result", "subtype": "success", "result": `{"word":"hi"}`, "structured_output": answer, "session_id": sid})
				continue
			case msg["content"] == "mcp":
				call("m1", "t1", "mcp__scanner__lookup", map[string]any{"query": "x"}, func() string { return "found" })
				call("m2", "t2", "Bash", map[string]any{"command": "echo hi"}, func() string { return "hi" })
				assistant("m3", map[string]any{"type": "text", "text": "Done."})
				_ = out.Encode(map[string]any{"type": "result", "subtype": "success", "result": "Done.", "session_id": sid})
				continue
			}
			// The first message's text is streamed, then repeated whole.
			stream("m1", "Working on it.")
			assistant("m1", map[string]any{"type": "text", "text": "Working on it."})
			call("m1", "t1", "Bash", map[string]any{"command": "echo hi"}, func() string { return "hi" })
			call("m2", "t2", "Write", map[string]any{"file_path": "out.txt", "content": "x"}, func() string {
				_ = os.WriteFile("out.txt", []byte("x"), 0o600)
				return "written"
			})
			assistant("m3", map[string]any{"type": "text", "text": " Done."})
			_ = out.Encode(map[string]any{"type": "result", "subtype": "success", "result": "Done.", "total_cost_usd": 0.5, "session_id": sid,
				"duration_ms": 1200, "duration_api_ms": 900, "num_turns": 3,
				"usage": map[string]any{"input_tokens": 10, "output_tokens": 20, "cache_read_input_tokens": 100, "cache_creation_input_tokens": 5}})
		}
	}
}

func initHookID(req map[string]any) string {
	hooks, _ := req["hooks"].(map[string]any)
	pre, _ := hooks["PreToolUse"].([]any)
	if len(pre) == 0 {
		return ""
	}
	m := pre[0].(map[string]any)
	if m["matcher"] != ".*" {
		return ""
	}
	ids, _ := m["hookCallbackIds"].([]any)
	if len(ids) == 0 {
		return ""
	}
	return ids[0].(string)
}

// With the gated tools, every call is asked of the client: a refused one
// does not run and the model is told the client's reason, an allowed one
// runs.
func TestClaudeGatedTurn(t *testing.T) {
	s := serve(t, ClaudeCode, Options{Tools: GatedTools})
	s.client.reason = "Only read-only commands may run."
	cwd := t.TempDir()
	id := s.newSession(t, cwd, nil, nil)
	assert.True(t, isUUID(string(id)), "the CLI needs a UUID session id")
	resp := s.prompt(t, id, "fix it")
	s.client.assertComplete(t)
	assert.Equal(t, acp.StopReasonEndTurn, resp.StopReason)
	require.NotNil(t, resp.Usage)
	assert.Equal(t, int64(10), resp.Usage.InputTokens)
	assert.Equal(t, int64(20), resp.Usage.OutputTokens)
	assert.Equal(t, int64(100), *resp.Usage.CachedReadTokens)
	assert.Equal(t, int64(5), *resp.Usage.CachedWriteTokens)
	assert.Equal(t, int64(135), resp.Usage.TotalTokens)
	assert.JSONEq(t, `{"durationApiMs":900,"durationMs":1200,"numTurns":3}`, string(resp.Meta[MetaRun]))

	argv := s.recorded()
	for _, want := range []string{"--restricted", "--strict-mcp-config", "--permission-prompt-tool\nstdio", "--input-format\nstream-json",
		"--include-partial-messages", "--tools\nBash,Read,Edit,Write,Grep,Glob", "--session-id\n" + string(id)} {
		assert.Contains(t, argv, want)
	}
	for _, unwanted := range []string{"--agent", "--allowedTools", "--mcp-config", "--no-session-persistence"} {
		assert.NotContains(t, argv, unwanted)
	}
	assert.Contains(t, argv, "CALL Bash false")
	assert.Contains(t, argv, "CALL Write true")

	s.client.mu.Lock()
	asked := strings.Join(s.client.asked, ",")
	var refusal string
	var cost float64
	var cmds []acp.AvailableCommand
	for _, u := range s.client.updates {
		if u.ToolCallUpdate != nil && u.ToolCallUpdate.ToolCallId == "t1" {
			if c, ok := u.ToolCallUpdate.Content.Value(); ok && len(c) > 0 && c[0].Content != nil && c[0].Content.Content.Text != nil {
				refusal = c[0].Content.Content.Text.Text
			}
		}
		if u.UsageUpdate != nil && u.UsageUpdate.Cost != nil {
			cost = u.UsageUpdate.Cost.Amount
		}
		if u.AvailableCommandsUpdate != nil {
			cmds = u.AvailableCommandsUpdate.AvailableCommands
		}
	}
	s.client.mu.Unlock()
	assert.Equal(t, "Bash:execute,Write:edit", asked, "both calls went through the gate hook to the client")
	assert.FileExists(t, filepath.Join(cwd, "out.txt"), "the allowed write ran")
	assert.Equal(t, "Working on it. Done.", s.client.text(), "streamed text is not repeated")
	status, _ := s.client.statuses()
	assert.Equal(t, acp.ToolCallStatusFailed, status["t1"])
	assert.Equal(t, acp.ToolCallStatusCompleted, status["t2"])
	assert.Equal(t, s.client.reason, refusal, "the CLI is told the client's reason")
	assert.Equal(t, 0.5, cost)
	require.Len(t, cmds, 2, "the CLI's slash commands are passed on")
	assert.Equal(t, "compact", cmds[0].Name)
	require.NotNil(t, cmds[0].Input)
	assert.Equal(t, "<instructions>", cmds[0].Input.Unstructured.Hint)
	assert.Nil(t, cmds[1].Input)
}

// With no built-in tools and trusted MCP servers, the session's MCP tools
// run without asking, anything else is asked, nothing is saved, and the
// servers' environment is in a private file.
func TestClaudeMCPSession(t *testing.T) {
	s := serve(t, ClaudeCode, Options{TrustMCP: true, Ephemeral: true})
	init, err := s.conn.Initialize(context.Background(), acp.InitializeRequest{ProtocolVersion: acp.ProtocolVersionNumber})
	require.NoError(t, err)
	assert.Nil(t, init.AgentCapabilities.SessionCapabilities.Resume, "nothing to resume")
	assert.True(t, strings.HasSuffix(init.AgentInfo.Name, "-claude"))

	id := s.newSession(t, t.TempDir(), testServers(), nil)
	s.prompt(t, id, "mcp")
	argv := s.recorded()
	assert.Equal(t, "", lineAfter(argv, "--tools"), "no built-in tools")
	assert.Contains(t, argv, "--no-session-persistence")
	cmdline, _, _ := strings.Cut(argv, "\nFILE ")
	assert.NotContains(t, cmdline, "/run/private/token", "the servers' environment stays off the command line")
	assert.Contains(t, argv, `FILE --mcp-config -rw------- {"mcpServers":{"scanner":{"args":["mcp"],"command":"/opt/scanner","env":{"SCANNER_TOKEN_FILE":"/run/private/token"},"type":"stdio"}}}`)
	assert.Contains(t, argv, "MENTIONS_OFF 1", "no file tools: a prompt's @path reads no file")
	assert.Contains(t, argv, "CALL mcp__scanner__lookup true")
	assert.Contains(t, argv, "CALL Bash false")
	s.client.mu.Lock()
	asked := strings.Join(s.client.asked, ",")
	s.client.mu.Unlock()
	assert.Equal(t, "Bash:execute", asked, "the trusted MCP tool was not asked about")
	status, starts := s.client.statuses()
	require.NotEmpty(t, starts)
	assert.Equal(t, "scanner: lookup", starts[0].Title)
	assert.Equal(t, acp.ToolCallStatusCompleted, status["t1"])

	_, err = s.conn.ResumeSession(context.Background(), acp.ResumeSessionRequest{SessionId: id, Cwd: t.TempDir()})
	assert.Error(t, err, "an ephemeral session cannot be resumed")

	// untrusted, the MCP tool is asked about too
	s = serve(t, ClaudeCode, Options{})
	id = s.newSession(t, t.TempDir(), testServers(), nil)
	s.prompt(t, id, "mcp")
	s.client.mu.Lock()
	asked = strings.Join(s.client.asked, ",")
	s.client.mu.Unlock()
	assert.Equal(t, "mcp__scanner__lookup:other,Bash:execute", asked)

	_, err = s.conn.NewSession(context.Background(), acp.NewSessionRequest{Cwd: t.TempDir(), McpServers: []acp.McpServer{{Http: &acp.McpServerHttpInline{Name: "web", Url: "https://example.com"}}}})
	assert.Error(t, err, "only stdio servers")
}

func TestClaudeAgentDefinition(t *testing.T) {
	s := serve(t, ClaudeCode, Options{Tools: GatedTools})
	cwd := t.TempDir()

	skills := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	for path, body := range map[string]string{
		"review/SKILL.md":      "---\nname: review\nallowed-tools: Bash\n---\nReview it.",
		"review/notes/more.md": "more",
		"other/SKILL.md":       "not asked for",
		"hooks/hooks.json":     "{}",
		".mcp.json":            "{}",
	} {
		p := filepath.Join(skills, filepath.FromSlash(path))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
	}
	require.NoError(t, os.WriteFile(outside, []byte("secret"), 0o600))
	symlinked := os.Symlink(outside, filepath.Join(skills, "review", "link.md")) == nil

	tools := []string{"Read", "Skill"}
	def := AgentDefinition{
		Name: "reviewer", Prompt: "You review code.", Tools: &tools, Model: "sonnet", MaxTurns: 3,
		OutputSchema: json.RawMessage(`{"type":"object","properties":{"word":{"type":"string"}}}`),
		Skills:       &Skills{Dir: skills, Names: []string{"review"}},
	}
	meta, err := def.Meta()
	require.NoError(t, err)
	id := s.newSession(t, cwd, nil, meta)
	resp := s.prompt(t, id, "review")
	assert.Equal(t, acp.StopReasonEndTurn, resp.StopReason)

	got := s.recorded()
	for _, want := range []string{
		"--restricted", "--strict-mcp-config", "--tools\nRead,Skill", "--agent\nreviewer", "--model\nsonnet",
		"--max-turns\n3", "--json-schema\n" + `{"type":"object","properties":{"word":{"type":"string"}}}`,
		`"tools":["Read","Skill","StructuredOutput"]`, `"prompt":"You review code."`, `"description":"reviewer"`,
		"FILE --agents -rw-------", "PLUGIN .claude-plugin/plugin.json", "PLUGIN skills/review/SKILL.md\n---\nname: review\n---\nReview it.", "PLUGIN skills/review/notes/more.md",
		"--settings\n" + `{"disableSkillShellExecution":true}`,
	} {
		assert.Contains(t, got, want)
	}
	for _, unwanted := range []string{"--allowedTools", "allowed-tools", "skills/other", "hooks", ".mcp.json", "link.md"} {
		assert.NotContains(t, got, unwanted)
	}
	if !symlinked {
		t.Log("symlinks are not available; the symlink case was not checked")
	}
	s.client.mu.Lock()
	asked := len(s.client.asked)
	for _, u := range s.client.updates {
		if u.ToolCall != nil && u.ToolCall.Title == claudeStructuredOutput {
			t.Error("the structured answer was reported as a tool call")
		}
	}
	s.client.mu.Unlock()
	assert.Zero(t, asked, "the structured answer needs no permission")
	assert.Equal(t, `{"word":"hi"}`, s.client.text())

	// The session's generated files go when it closes.
	agents := lineAfter(got, "--agents")
	require.FileExists(t, agents)
	_, err = s.conn.CloseSession(context.Background(), acp.CloseSessionRequest{SessionId: id})
	require.NoError(t, err)
	_, err = os.Stat(filepath.Dir(agents))
	assert.True(t, os.IsNotExist(err), "the session's temporary directory is gone")
}

func TestClaudeRefusesInvalidAgent(t *testing.T) {
	s := serve(t, ClaudeCode, Options{})
	cwd := t.TempDir()
	for _, def := range []string{
		`{"name":"Bad Name","prompt":"x"}`,
		`{"name":"a","prompt":"x","tools":["WebFetch"]}`,
		`{"name":"a","prompt":"x","tools":["Bash"]}`, // no built-in tools in this adapter
		`{"name":"a","prompt":"x","skills":{"dir":"` + filepath.ToSlash(cwd) + `","names":["missing"]}}`,
	} {
		_, err := s.conn.NewSession(context.Background(), acp.NewSessionRequest{Cwd: cwd, McpServers: []acp.McpServer{}, Meta: acp.Meta{MetaAgent: json.RawMessage(def)}})
		var re *acp.RequestError
		if !errors.As(err, &re) || re.Code != -32602 {
			t.Errorf("%s: err = %v, want invalid params", def, err)
		}
	}
	_, err := s.conn.NewSession(context.Background(), acp.NewSessionRequest{Cwd: "relative", McpServers: []acp.McpServer{}})
	assert.Error(t, err)
}

func TestClaudeResumeAndCancel(t *testing.T) {
	s := serve(t, ClaudeCode, Options{Tools: GatedTools})
	cwd := t.TempDir()
	const id = "0f8fad5b-d9cb-469f-a165-70867728950e"
	_, err := s.conn.ResumeSession(context.Background(), acp.ResumeSessionRequest{SessionId: id, Cwd: cwd})
	require.NoError(t, err)
	done := make(chan acp.PromptResponse, 1)
	go func() {
		resp, _ := s.conn.Prompt(context.Background(), acp.PromptRequest{SessionId: id, Prompt: []acp.ContentBlock{acp.TextBlock("block")}})
		done <- resp
	}()
	require.Eventually(t, func() bool { return s.recorded() != "" }, 10*time.Second, 20*time.Millisecond, "the CLI never started")
	time.Sleep(200 * time.Millisecond)
	require.NoError(t, s.conn.Cancel(context.Background(), acp.CancelNotification{SessionId: id}))
	select {
	case resp := <-done:
		assert.Equal(t, acp.StopReasonCancelled, resp.StopReason)
	case <-time.After(10 * time.Second):
		t.Fatal("the turn did not end after session/cancel")
	}
	assert.Contains(t, s.recorded(), "--resume\n"+id)

	_, err = s.conn.ResumeSession(context.Background(), acp.ResumeSessionRequest{SessionId: "not-a-uuid", Cwd: cwd})
	assert.Error(t, err, "an id the CLI cannot take")
}

// Recorded transcripts of the real CLI, replayed through the adapter: text
// streams once, a tool call is reported from its start, and an interrupted
// turn ends as cancelled.
func TestClaudeTranscripts(t *testing.T) {
	run := func(name, prompt string, cancel bool) (*served, acp.PromptResponse) {
		t.Setenv(envFixture, fixturePath(t, name))
		s := serve(t, ClaudeCode, Options{TrustMCP: true, Ephemeral: true})
		id := s.newSession(t, t.TempDir(), nil, nil)
		if !cancel {
			return s, s.prompt(t, id, prompt)
		}
		done := make(chan acp.PromptResponse, 1)
		go func() { done <- s.prompt(t, id, prompt) }()
		require.Eventually(t, func() bool { return s.client.text() != "" }, 10*time.Second, 10*time.Millisecond)
		require.NoError(t, s.conn.Cancel(context.Background(), acp.CancelNotification{SessionId: id}))
		return s, <-done
	}

	s, resp := run("claude-text.jsonl", "Reply with ok", false)
	assert.Equal(t, acp.StopReasonEndTurn, resp.StopReason)
	assert.Equal(t, "ok", s.client.text())

	s, resp = run("claude-tool.jsonl", "search", false)
	assert.Equal(t, acp.StopReasonEndTurn, resp.StopReason)
	assert.Contains(t, s.client.text(), "ok")
	assert.Equal(t, "ok", s.client.lastMessage(t))
	status, starts := s.client.statuses()
	require.Len(t, starts, 1)
	assert.Equal(t, "cnspec: search", starts[0].Title)
	assert.Equal(t, acp.ToolCallStatusCompleted, status[starts[0].ToolCallId])

	_, resp = run("claude-cancel.jsonl", "count", true)
	assert.Equal(t, acp.StopReasonCancelled, resp.StopReason)
}

func TestDescribeClaudeTool(t *testing.T) {
	cwd, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // Windows
	abs := func(rel string) string { return filepath.Join(cwd, filepath.FromSlash(rel)) }
	q := func(path string) string { b, _ := json.Marshal(path); return string(b) }
	for _, tc := range []struct {
		tool, input string
		kind        acp.ToolKind
		path        string
		title       string
	}{
		{"Bash", `{"command":"go version"}`, acp.ToolKindExecute, "", "go version"},
		{"Read", `{"file_path":` + q(abs("a.go")) + `}`, acp.ToolKindRead, abs("a.go"), "Read " + abs("a.go")},
		{"Edit", `{"file_path":"a.go"}`, acp.ToolKindEdit, abs("a.go"), "Edit a.go"},
		{"Write", `{"file_path":` + q(abs("b.go")) + `}`, acp.ToolKindEdit, abs("b.go"), "Write " + abs("b.go")},
		{"Grep", `{"pattern":"x","path":"src"}`, acp.ToolKindSearch, abs("src"), "Grep x"},
		{"Grep", `{"pattern":"x"}`, acp.ToolKindSearch, cwd, "Grep x"},
		{"Glob", `{"pattern":"**/*.go"}`, acp.ToolKindSearch, cwd, "Glob **/*.go"},
		{"WebFetch", `{"url":"https://x"}`, acp.ToolKindFetch, "", "Fetch https://x"},
		{"mcp__scanner__lookup", `{"q":1}`, acp.ToolKindOther, "", "scanner: lookup"},
		{"Read", ``, acp.ToolKindRead, "", "Read"},
		{"Read", `{"file_path":"~/notes.txt"}`, acp.ToolKindRead, filepath.Join(home, "notes.txt"), "Read ~/notes.txt"},
		{"Grep", `{"pattern":"x","path":"~"}`, acp.ToolKindSearch, home, "Grep x"},
		{"Glob", `{"pattern":"*.go","path":"~/src"}`, acp.ToolKindSearch, filepath.Join(home, "src"), "Glob *.go"},
		{"Write", `{"file_path":"~x"}`, acp.ToolKindEdit, abs("~x"), "Write ~x"},
		{"Mystery", `{}`, acp.ToolKindOther, "", "Mystery"},
	} {
		info := describeClaudeTool(tc.tool, json.RawMessage(tc.input), cwd)
		assert.Equal(t, tc.kind, info.kind, tc.tool)
		assert.Equal(t, tc.title, info.title, tc.tool)
		var path string
		if len(info.locations) > 0 {
			path = info.locations[0].Path
		}
		assert.Equal(t, tc.path, path, tc.tool)
	}
}

// A search names every directory it reaches: the working directory when it
// names none, and the directory of a Glob pattern that leaves it.
func TestSearchLocations(t *testing.T) {
	cwd := t.TempDir()
	other := t.TempDir()
	paths := func(locs []acp.ToolCallLocation) []string {
		var out []string
		for _, l := range locs {
			out = append(out, l.Path)
		}
		return out
	}
	for _, tc := range []struct {
		tool, path, pattern string
		want                []string
	}{
		{"Grep", "", "secret", []string{cwd}},
		{"Grep", "src", "secret", []string{filepath.Join(cwd, "src")}},
		{"Grep", other, "secret", []string{other}},
		{"Glob", "", "**/*.go", []string{cwd}},
		{"Glob", "", "../*.go", []string{cwd, filepath.Dir(cwd)}},
		{"Glob", "", "../..", []string{cwd, filepath.Dir(filepath.Dir(cwd))}},
		{"Glob", "", filepath.Join(other, "**", "*.go"), []string{cwd, other}},
		{"Glob", "", filepath.Join(other, "a", "*.go"), []string{cwd, filepath.Join(other, "a")}},
		{"Glob", "src", "../../*", []string{filepath.Join(cwd, "src"), filepath.Dir(cwd)}},
		{"Glob", "", "..foo/*.go", []string{cwd}},
	} {
		assert.Equal(t, tc.want, paths(searchLocations(tc.tool, tc.path, tc.pattern, cwd)), tc.tool+" "+tc.path+" "+tc.pattern)
	}
}
