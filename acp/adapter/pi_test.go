// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package adapter

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The fake pi's switches.
const (
	envPiExisting = "ACP_FAKE_PI_EXISTING" // the session id get_state reports messages for
	envPiNoGate   = "ACP_FAKE_PI_NO_GATE"  // get_commands does not list the gate
	envPiSkill    = "ACP_FAKE_PI_SKILL"    // get_commands lists a skill
)

// argsAfter are the arguments after each flag in the fake's command line.
func argsAfter(flag string) []string {
	var out []string
	for i, a := range os.Args {
		if a == flag && i+1 < len(os.Args) {
			out = append(out, os.Args[i+1])
		}
	}
	return out
}

// fakePi stands in for `pi --mode rpc`, as pi 1.8.0 speaks it, and plays the
// gate extension's part by sending the extension UI request the extension
// sends before each tool call, with the path made absolute. It records its
// argv, its extension and system prompt files, and each tool result the
// model would see.
//
// A prompt "block" waits for abort; "turns" starts model turns until
// aborted; "mcp" calls the scanner server's lookup tool and then bash; any
// other prompt makes two tool calls, `touch ran-bash` and a write of out.txt,
// each run only if the answer allows it.
func fakePi() {
	record := strings.Join(os.Args[1:], "\n")
	var gate string
	for _, e := range argsAfter("--extension") {
		if e != "builtin:mcp" {
			gate = e
			b, _ := os.ReadFile(e)
			st, _ := os.Stat(e)
			record += "\nEXTENSION " + st.Mode().Perm().String() + " " + string(b)
		}
	}
	for _, flag := range []string{"--append-system-prompt", "--system-prompt"} {
		if f := argAfter(flag); f != "" {
			b, _ := os.ReadFile(f)
			record += "\nFILE " + flag + " " + string(b)
		}
	}
	_ = os.WriteFile(os.Getenv(envRecord), []byte(record), 0o600)
	cwd, _ := os.Getwd()

	enc := json.NewEncoder(os.Stdout)
	emit := func(v map[string]any) { _ = enc.Encode(v) }
	lines := stdinLines()
	respond := func(m map[string]any, data any) {
		emit(map[string]any{"id": m["id"], "type": "response", "command": m["type"], "success": true, "data": data})
	}
	// waitAbort answers commands until abort, and reports whether it came.
	waitAbort := func(timeout time.Duration) bool {
		for {
			select {
			case m, ok := <-lines:
				if !ok {
					return false
				}
				respond(m, nil)
				if m["type"] == "abort" {
					return true
				}
			case <-time.After(timeout):
				return false
			}
		}
	}
	usage := map[string]any{"input": 100, "output": 10, "cacheRead": 40, "cacheWrite": 3, "reasoning": 4, "totalTokens": 153,
		"cost": map[string]any{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "total": 0.01}}
	assistant := func(content ...map[string]any) {
		stop := "stop"
		for _, c := range content {
			if c["type"] == "toolCall" {
				stop = "toolUse"
			}
		}
		emit(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "content": content, "usage": usage, "stopReason": stop}})
	}
	uiSeq := 0
	// ask asks the host about a tool call, as the extension does, and
	// returns the decoded answer.
	ask := func(id, tool string, input map[string]any) (bool, string) {
		uiSeq++
		uiID := "ui-" + string(rune('0'+uiSeq))
		q, _ := json.Marshal(map[string]any{"toolCallId": id, "toolName": tool, "input": input})
		emit(map[string]any{"type": "extension_ui_request", "id": uiID, "method": "input", "title": piPermissionTitle, "placeholder": string(q)})
		for m := range lines {
			if m["type"] == "extension_ui_response" && m["id"] == uiID {
				var d struct {
					Allow  bool   `json:"allow"`
					Reason string `json:"reason"`
				}
				v, _ := m["value"].(string)
				_ = json.Unmarshal([]byte(v), &d)
				return d.Allow, d.Reason
			}
			respond(m, nil)
		}
		return false, ""
	}
	tool := func(id, name string, args map[string]any, run func()) {
		input := map[string]any{}
		for k, v := range args {
			input[k] = v
		}
		if p, ok := input["path"].(string); ok {
			input["path"] = filepath.Join(cwd, p)
		}
		emit(map[string]any{"type": "tool_execution_start", "toolCallId": id, "toolName": name, "args": args})
		allow, reason := ask(id, name, input)
		text := reason
		if allow {
			run()
			text = "ok"
		}
		logLine("RESULT " + id + " " + text)
		emit(map[string]any{"type": "tool_execution_end", "toolCallId": id, "toolName": name, "isError": !allow,
			"result": map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}})
	}

	for m := range lines {
		switch m["type"] {
		case "get_state":
			n := 0
			if sid := argAfter("--session-id"); sid != "" && sid == os.Getenv(envPiExisting) {
				n = 3
			}
			respond(m, map[string]any{"sessionId": argAfter("--session-id"), "messageCount": n})
		case "get_commands":
			cmds := []any{}
			if os.Getenv(envPiNoGate) == "" {
				cmds = append(cmds, map[string]any{"name": piGateCommand, "source": "extension", "sourceInfo": map[string]any{"path": gate, "source": "cli"}})
			}
			if slices.Contains(os.Args, "builtin:mcp") {
				cmds = append(cmds, map[string]any{"name": "mcp", "source": "extension", "sourceInfo": map[string]any{"path": "builtin:mcp", "source": "builtin"}})
			}
			if os.Getenv(envPiSkill) != "" {
				cmds = append(cmds, map[string]any{"name": "skill:review", "source": "skill", "sourceInfo": map[string]any{"path": "/x"}})
			}
			respond(m, map[string]any{"commands": cmds})
		case "prompt":
			respond(m, map[string]any{"disposition": "started"})
			if os.Getenv(envFixture) != "" {
				replay(fixtureLines(), func(l string) bool { return strings.Contains(l, `"type":"response"`) },
					func(l string) bool { return strings.Contains(l, `"text_delta"`) }, func() { waitAbort(10 * time.Second) })
				continue
			}
			emit(map[string]any{"type": "agent_start"})
			switch m["message"] {
			case "block":
				emit(map[string]any{"type": "turn_start"})
				aborted := waitAbort(10 * time.Second)
				emit(map[string]any{"type": "agent_end", "messages": []any{}, "willRetry": false})
				emit(map[string]any{"type": "agent_settled", "aborted": aborted})
			case "turns":
				aborted := false
				for range 5 {
					emit(map[string]any{"type": "turn_start"})
					if waitAbort(300 * time.Millisecond) {
						aborted = true
						break
					}
					assistant(map[string]any{"type": "text", "text": "turn"})
					emit(map[string]any{"type": "turn_end"})
				}
				emit(map[string]any{"type": "agent_settled", "aborted": aborted})
			case "mcp":
				emit(map[string]any{"type": "turn_start"})
				lookup := map[string]any{"query": "x"}
				bash := map[string]any{"command": "touch ran-bash"}
				assistant(
					map[string]any{"type": "toolCall", "id": "t1", "name": "mcp__scanner__lookup", "arguments": lookup},
					map[string]any{"type": "toolCall", "id": "t2", "name": "bash", "arguments": bash},
				)
				tool("t1", "mcp__scanner__lookup", lookup, func() {})
				tool("t2", "bash", bash, func() { _ = os.WriteFile("ran-bash", nil, 0o600) })
				emit(map[string]any{"type": "turn_end"})
				emit(map[string]any{"type": "agent_settled", "aborted": false})
			default:
				emit(map[string]any{"type": "turn_start"})
				bash := map[string]any{"command": "touch ran-bash"}
				write := map[string]any{"path": "out.txt", "content": "x\n"}
				// The first message streams, then comes whole.
				emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "thinking_delta", "delta": "Let me look."}})
				emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_delta", "delta": "Working."}})
				emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "toolcall_start", "id": "c1", "toolName": "bash"}})
				assistant(
					map[string]any{"type": "thinking", "thinking": "Let me look."},
					map[string]any{"type": "text", "text": "Working."},
					map[string]any{"type": "toolCall", "id": "c1", "name": "bash", "arguments": bash},
					map[string]any{"type": "toolCall", "id": "f1", "name": "write", "arguments": write},
				)
				tool("c1", "bash", bash, func() { _ = os.WriteFile("ran-bash", nil, 0o600) })
				tool("f1", "write", write, func() { _ = os.WriteFile("out.txt", []byte("x\n"), 0o600) })
				emit(map[string]any{"type": "turn_end"})
				emit(map[string]any{"type": "turn_start"})
				assistant(map[string]any{"type": "text", "text": "Done."})
				emit(map[string]any{"type": "turn_end"})
				emit(map[string]any{"type": "agent_end", "messages": []any{}, "willRetry": false})
				emit(map[string]any{"type": "agent_settled", "aborted": false})
			}
		default:
			if m["id"] != nil {
				respond(m, nil)
			}
		}
	}
}

func TestPiGatedTurn(t *testing.T) {
	s := serve(t, PiCLI, Options{Tools: GatedTools})
	s.client.reason = "only read-only commands may run"
	cwd := t.TempDir()
	id := s.newSession(t, cwd, nil, nil)
	assert.True(t, isUUID(string(id)))
	resp := s.prompt(t, id, "fix it")
	s.client.assertComplete(t)
	assert.Equal(t, acp.StopReasonEndTurn, resp.StopReason)

	rec := s.recorded()
	// Isolation: none of the user's extensions, packages, skills, templates,
	// themes, context files, MCP or project files, and only the gate.
	for _, want := range append(slices.Clone(piIsolation), "--mode\nrpc", "--no-mcp", "--session-id\n"+string(id),
		"--tools\nread,bash,edit,write,grep,find,ls", "FILE --append-system-prompt "+piNote) {
		assert.Contains(t, rec, want)
	}
	assert.Equal(t, 1, strings.Count(rec, "--extension"), "only the gate")
	for _, unwanted := range []string{"--model", "--no-session", "builtin:mcp", "--system-prompt"} {
		assert.NotContains(t, rec, unwanted)
	}
	for _, want := range []string{"EXTENSION -rw-------", `pi.on("tool_call"`, "block: true", "ctx.ui.input(TITLE", piPermissionTitle, "signal: ctx.signal"} {
		assert.Contains(t, rec, want, "the gate extension")
	}
	assert.NotContains(t, rec, "registerMcpServer")

	// The refused command did not run and the model was told why; the
	// allowed write did.
	assert.NoFileExists(t, filepath.Join(cwd, "ran-bash"))
	assert.Contains(t, rec, "RESULT c1 only read-only commands may run")
	assert.FileExists(t, filepath.Join(cwd, "out.txt"))

	s.client.mu.Lock()
	asked := strings.Join(s.client.asked, ",")
	var thought []string
	firstSeen := map[acp.ToolCallId]bool{}
	for _, u := range s.client.updates {
		switch {
		case u.AgentThoughtChunk != nil && u.AgentThoughtChunk.Content.Text != nil:
			thought = append(thought, u.AgentThoughtChunk.Content.Text.Text)
		case u.ToolCall != nil:
			assert.False(t, firstSeen[u.ToolCall.ToolCallId], "tool call %s started twice", u.ToolCall.ToolCallId)
			firstSeen[u.ToolCall.ToolCallId] = true
		case u.ToolCallUpdate != nil:
			assert.True(t, firstSeen[u.ToolCallUpdate.ToolCallId], "tool call %s updated before it started", u.ToolCallUpdate.ToolCallId)
		}
	}
	s.client.mu.Unlock()
	assert.Equal(t, "bash:execute,write:edit", asked)
	assert.Equal(t, "Working.\n\nDone.", s.client.text(), "streamed text is not repeated")
	assert.Equal(t, "Let me look.", strings.Join(thought, ""))
	status, starts := s.client.statuses()
	assert.Equal(t, acp.ToolCallStatusFailed, status["c1"])
	assert.Equal(t, acp.ToolCallStatusCompleted, status["f1"])
	var editPath string
	for _, st := range starts {
		if st.Kind == acp.ToolKindEdit && len(st.Locations) > 0 {
			editPath = st.Locations[0].Path
		}
	}
	assert.Equal(t, filepath.Join(cwd, "out.txt"), editPath)

	// Two model calls' usage, added up; pi's buckets already do not overlap.
	require.NotNil(t, resp.Usage)
	u := resp.Usage
	assert.Equal(t, []int64{200, 20, 80, 6, 8, 306}, []int64{u.InputTokens, u.OutputTokens, *u.CachedReadTokens, *u.CachedWriteTokens, *u.ThoughtTokens, u.TotalTokens})
	var run struct {
		DurationMs int64 `json:"durationMs"`
		NumTurns   int   `json:"numTurns"`
	}
	require.NoError(t, json.Unmarshal(resp.Meta[MetaRun], &run))
	assert.Positive(t, run.DurationMs)
	assert.Equal(t, 2, run.NumTurns)
}

// With no built-in tools and trusted MCP servers: pi's MCP support and the
// session's servers only, their tools run without asking, the definition's
// prompt replaces pi's system prompt, and nothing is saved.
func TestPiMCPSession(t *testing.T) {
	t.Setenv("PI_CODING_AGENT_DIR", t.TempDir())
	s := serve(t, PiCLI, Options{TrustMCP: true, Ephemeral: true, ReplaceSystemPrompt: true})
	meta, err := AgentDefinition{Name: "scanner", Prompt: "Use the scanner."}.Meta()
	require.NoError(t, err)
	cwd := t.TempDir()
	id := s.newSession(t, cwd, testServers(), meta)
	s.prompt(t, id, "mcp")

	rec := s.recorded()
	for _, want := range []string{"--extension\nbuiltin:mcp", "--no-session", "--no-builtin-tools\n--tools\nmcp__scanner__*",
		"FILE --system-prompt Use the scanner.", `pi.registerMcpServer("scanner", {`, `"exposure":"direct"`,
		`"SCANNER_TOKEN_FILE":"/run/private/token"`, "RESULT t1 ok"} {
		assert.Contains(t, rec, want)
	}
	assert.NotContains(t, rec, "--no-mcp")
	assert.NotContains(t, rec, "--session-id")
	assert.NotContains(t, strings.Split(rec, "\nEXTENSION")[0], "/run/private/token", "the servers' environment stays off the command line")
	assert.NotContains(t, rec, piNote, "no call of this session is asked")
	assert.NoFileExists(t, filepath.Join(cwd, "ran-bash"), "bash is not a tool of this session")
	s.client.mu.Lock()
	asked := strings.Join(s.client.asked, ",")
	s.client.mu.Unlock()
	assert.Equal(t, "bash:execute", asked, "the trusted MCP tool was not asked about")
	_, starts := s.client.statuses()
	require.NotEmpty(t, starts)
	assert.Equal(t, "scanner: lookup", starts[0].Title)

	// a server of the user's pi config named like the session's would take
	// its place
	dir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "mcp.json"), []byte(`{"mcpServers":{"scanner":{"command":"x"}}}`), 0o600))
	_, err = s.conn.NewSession(context.Background(), acp.NewSessionRequest{Cwd: t.TempDir(), McpServers: testServers()})
	assert.ErrorContains(t, err, `would take the place of the session`)
}

func TestPiAgentDefinition(t *testing.T) {
	s := serve(t, PiCLI, Options{Tools: GatedTools})
	cwd := t.TempDir()
	def := json.RawMessage(`{"name":"reviewer","prompt":"You review code.","tools":["Read","Bash","Skill"],"model":"anthropic/claude-sonnet-5-5:high","maxTurns":1}`)
	id := s.newSession(t, cwd, nil, acp.Meta{MetaAgent: def})
	resp := s.prompt(t, id, "turns")
	assert.Equal(t, acp.StopReasonMaxTurnRequests, resp.StopReason, "maxTurns 1")
	rec := s.recorded()
	for _, want := range []string{"--tools\nread,ls,bash\n", "--model\nanthropic/claude-sonnet-5-5:high", "FILE --append-system-prompt You review code.\n\n" + piNote} {
		assert.Contains(t, rec, want)
	}

	empty := json.RawMessage(`{"name":"talker","prompt":"Just talk.","tools":[]}`)
	s.newSession(t, cwd, nil, acp.Meta{MetaAgent: empty})
	rec = s.recorded()
	assert.Contains(t, rec, "--no-tools", "an empty tool list")
	assert.NotContains(t, rec, "--tools\n")

	_, err := s.conn.NewSession(context.Background(), acp.NewSessionRequest{Cwd: cwd, McpServers: []acp.McpServer{}, Meta: acp.Meta{MetaAgent: json.RawMessage(`{"name":"x"}`)}})
	assert.Error(t, err, "a definition without a prompt")
}

func TestPiResume(t *testing.T) {
	s := serve(t, PiCLI, Options{Tools: GatedTools})
	cwd := t.TempDir()
	const id = "6b0c7a4e-1d2f-4a5b-8c9d-0e1f2a3b4c5d"
	t.Setenv(envPiExisting, id)
	_, err := s.conn.ResumeSession(context.Background(), acp.ResumeSessionRequest{SessionId: id, Cwd: cwd})
	require.NoError(t, err)
	assert.Contains(t, s.recorded(), "--session-id\n"+id)
	resp := s.prompt(t, id, "again")
	assert.Equal(t, acp.StopReasonEndTurn, resp.StopReason)
	// Resuming it again replaces the running process.
	_, err = s.conn.ResumeSession(context.Background(), acp.ResumeSessionRequest{SessionId: id, Cwd: cwd})
	require.NoError(t, err)
	list, err := s.conn.ListSessions(context.Background(), acp.ListSessionsRequest{})
	require.NoError(t, err)
	assert.Len(t, list.Sessions, 1)

	_, err = s.conn.ResumeSession(context.Background(), acp.ResumeSessionRequest{SessionId: "0f0c7a4e-1d2f-4a5b-8c9d-0e1f2a3b4c5d", Cwd: cwd})
	assert.Error(t, err, "a session pi has no messages for")
	_, err = s.conn.ResumeSession(context.Background(), acp.ResumeSessionRequest{SessionId: "../x", Cwd: cwd})
	assert.Error(t, err, "a session id that is not a UUID")
}

func TestPiCancel(t *testing.T) {
	s := serve(t, PiCLI, Options{Tools: GatedTools})
	id := s.newSession(t, t.TempDir(), nil, nil)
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

// pi goes on without an extension that fails to load: a session whose pi
// shows no gate, or shows resources of the user's, is refused.
func TestPiRequiresTheGate(t *testing.T) {
	s := serve(t, PiCLI, Options{})
	t.Setenv(envPiNoGate, "1")
	_, err := s.conn.NewSession(context.Background(), acp.NewSessionRequest{Cwd: t.TempDir(), McpServers: []acp.McpServer{}})
	assert.ErrorContains(t, err, "permission extension")
	t.Setenv(envPiNoGate, "")
	t.Setenv(envPiSkill, "1")
	_, err = s.conn.NewSession(context.Background(), acp.NewSessionRequest{Cwd: t.TempDir(), McpServers: []acp.McpServer{}})
	assert.ErrorContains(t, err, "skill skill:review")
}

func TestPiTranscripts(t *testing.T) {
	run := func(name string, cancel bool) (*served, acp.PromptResponse) {
		t.Setenv(envFixture, fixturePath(t, name))
		s := serve(t, PiCLI, Options{TrustMCP: true, Ephemeral: true})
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

	s, resp := run("pi-text.jsonl", false)
	assert.Equal(t, acp.StopReasonEndTurn, resp.StopReason)
	assert.Equal(t, "ok", strings.ToLower(strings.TrimSpace(s.client.text())))

	s, resp = run("pi-tool.jsonl", false)
	assert.Equal(t, acp.StopReasonEndTurn, resp.StopReason)
	assert.NotEmpty(t, s.client.text())
	assert.Equal(t, "ok", strings.TrimSpace(s.client.lastMessage(t)))
	status, starts := s.client.statuses()
	require.Len(t, starts, 1)
	assert.Equal(t, "cnspec: search", starts[0].Title)
	assert.Equal(t, acp.ToolCallStatusCompleted, status[starts[0].ToolCallId])
	var thought bool
	s.client.mu.Lock()
	for _, u := range s.client.updates {
		thought = thought || u.AgentThoughtChunk != nil
	}
	s.client.mu.Unlock()
	assert.True(t, thought, "the model's thinking streams as thoughts")

	_, resp = run("pi-cancel.jsonl", true)
	assert.Equal(t, acp.StopReasonCancelled, resp.StopReason)
}

// Dialogs the extension does not open are answered no, and a warning pi
// notified is added to the error of a failed turn.
func TestPiDialogsAndWarnings(t *testing.T) {
	s := &piSession{owner: NewPi(Options{}), events: make(chan piRecord, 4), turnEnd: make(chan struct{})}
	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer r.Close()
	s.proc = &proc{stdin: w, exited: make(chan struct{})}
	s.dispatch([]byte(`{"type":"extension_ui_request","id":"x1","method":"confirm","title":"Allow?"}`))
	buf := make([]byte, 256)
	n, _ := r.Read(buf)
	assert.JSONEq(t, `{"type":"extension_ui_response","id":"x1","cancelled":true}`, string(buf[:n]))

	s.dispatch([]byte(`{"type":"extension_ui_request","id":"x2","method":"notify","message":"MCP servers need attention","notifyType":"warning"}`))
	turn := &piTurn{started: map[string]bool{}, described: map[string]bool{}}
	s.report(turn, piRecord{Type: "message_end", Message: json.RawMessage(`{"role":"assistant","stopReason":"error","errorMessage":"connection refused"}`)})
	_, err = s.settle(turn, piRecord{Type: "agent_settled"}, time.Now())
	assert.ErrorContains(t, err, "pi: connection refused (MCP servers need attention)")
}

func TestDescribePiTool(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cwd := filepath.Join(t.TempDir(), "proj")
	for _, tc := range []struct {
		tool, input string
		kind        acp.ToolKind
		path        string
	}{
		{"bash", `{"command":"go test ./..."}`, acp.ToolKindExecute, ""},
		{"read", `{"path":"a.go"}`, acp.ToolKindRead, filepath.Join(cwd, "a.go")},
		{"read", `{"path":"@a.go"}`, acp.ToolKindRead, filepath.Join(cwd, "a.go")},
		{"edit", `{"path":"~/.bashrc","edits":[]}`, acp.ToolKindEdit, filepath.Join(home, ".bashrc")},
		{"write", `{"path":"../x"}`, acp.ToolKindEdit, filepath.Join(cwd, "..", "x")},
		{"grep", `{"pattern":"TODO"}`, acp.ToolKindSearch, cwd},
		{"find", `{"pattern":"*.go","path":"src"}`, acp.ToolKindSearch, filepath.Join(cwd, "src")},
		{"ls", `{}`, acp.ToolKindRead, cwd},
		{"mcp__scanner__lookup", `{}`, acp.ToolKindOther, ""},
		{"web_fetch", `{"url":"https://example.com"}`, acp.ToolKindOther, ""},
	} {
		info := describePiTool(tc.tool, json.RawMessage(tc.input), cwd)
		assert.Equal(t, tc.kind, info.kind, "%s %s", tc.tool, tc.input)
		var got string
		if len(info.locations) > 0 {
			got = info.locations[0].Path
		}
		assert.Equal(t, tc.path, got, "%s %s", tc.tool, tc.input)
	}
}
