// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

// This adapter presents Codex as an ACP agent. Delete this file once Codex
// speaks ACP itself, and start it in that mode from Agents.
//
// It runs `codex app-server`, Codex's long-lived JSON-RPC mode, one process
// per session: initialize, thread/start with a read-only sandbox and
// approval policy "never", then turn/start per prompt, streaming item and
// turn notifications, and turn/interrupt to cancel. The built-in shell,
// browser, computer-use, apps, plugins, hooks, image and multi-agent tools
// are disabled, web search and history are off, and cnspec's MCP server is
// added with -c mcp_servers.<name>.* overrides, its tools pre-approved.
// Codex merges -c tables into the user's config rather than replacing
// them, so every other MCP server it would load (codex mcp list) is turned
// off by name; the empty working directory keeps project configs out. Its
// patch tool cannot be turned off: the read-only sandbox refuses it.
//
// Codex has no slash commands to pass on: its app-server lists skills,
// models and the like, but no commands, so the adapter sends no
// available_commands_update.

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	acp "github.com/coder/acp-go-sdk"
)

// codexDisabled are the Codex features turned off for a cnspec session.
var codexDisabled = []string{"shell_tool", "unified_exec", "browser_use", "browser_use_external", "computer_use", "in_app_browser",
	"apps", "plugins", "hooks", "image_generation", "multi_agent", "view_image", "memories"}

// codexFlags turn off the features and the settings that reach beyond
// cnspec's tools.
func codexFlags() []string {
	var args []string
	for _, f := range codexDisabled {
		args = append(args, "--disable", f)
	}
	return append(args, "-c", `web_search="disabled"`, "-c", `history.persistence="none"`)
}

// codexServers lists the MCP servers Codex would load with codexFlags.
var codexServers = func(f Found, dir string) ([]string, error) {
	cmd, err := command(f, dir, append(codexFlags(), "mcp", "list", "--json")...)
	if err != nil {
		return nil, err
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("codex mcp list: %w", err)
	}
	var list []struct{ Name string }
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("codex mcp list: %w", err)
	}
	var names []string
	for _, s := range list {
		names = append(names, s.Name)
	}
	return names, nil
}

// codexArgs is the command line for a session with the given MCP servers;
// others are the servers Codex would load besides, which it turns off.
func codexArgs(servers []acp.McpServer, others []string) ([]string, error) {
	args := append([]string{"app-server"}, codexFlags()...)
	for _, name := range others {
		if slices.ContainsFunc(servers, func(s acp.McpServer) bool { return s.Stdio != nil && s.Stdio.Name == name }) {
			continue
		}
		if strings.ContainsAny(name, ".\"\\=") { // -c cannot name it
			return nil, fmt.Errorf("codex has an MCP server %q cnspec cannot turn off; rename it to use Codex here", name)
		}
		args = append(args, "-c", "mcp_servers."+name+".enabled=false")
	}
	for _, s := range servers {
		if s.Stdio == nil {
			continue
		}
		key := "mcp_servers." + s.Stdio.Name
		quoted := make([]string, len(s.Stdio.Args))
		for i, a := range s.Stdio.Args {
			quoted[i] = strconv.Quote(a)
		}
		env := map[string]string{}
		for _, e := range s.Stdio.Env {
			env[e.Name] = e.Value
		}
		var kv []string
		for _, k := range slices.Sorted(maps.Keys(env)) {
			kv = append(kv, strconv.Quote(k)+"="+strconv.Quote(env[k]))
		}
		args = append(args,
			"-c", key+".command="+strconv.Quote(s.Stdio.Command),
			"-c", key+".args=["+strings.Join(quoted, ",")+"]",
			"-c", key+".env={"+strings.Join(kv, ",")+"}",
			// cnspec's tools only read, or open a form the user confirms:
			// they need no approval, which the policy "never" would refuse.
			"-c", key+`.default_tools_approval_mode="approve"`,
		)
	}
	return args, nil
}

type codexAdapter struct {
	lineProc
	nextID  int
	pending map[int]chan codexResponse
	thread  string
	turnID  string
}

type codexResponse struct {
	Result json.RawMessage
	Error  *struct {
		Message string `json:"message"`
	}
}

func newCodexAdapter(f Found, dir string, sink Sink) *codexAdapter {
	return &codexAdapter{lineProc: newLineProc("codex", f, dir, sink), pending: map[int]chan codexResponse{}}
}

func (a *codexAdapter) Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{
		ProtocolVersion: ProtocolVersion,
		AgentInfo:       &acp.Implementation{Name: "codex (cnspec adapter)", Version: "1"},
		AuthMethods:     []acp.AuthMethod{},
	}, nil
}

func (a *codexAdapter) NewSession(ctx context.Context, req acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	others, err := codexServers(a.f, a.dir)
	if err != nil {
		return acp.NewSessionResponse{}, err
	}
	args, err := codexArgs(req.McpServers, others)
	if err != nil {
		return acp.NewSessionResponse{}, err
	}
	m := &codexMapper{}
	if err := a.start(args, func(line []byte) { a.line(m, line) }); err != nil {
		return acp.NewSessionResponse{}, err
	}

	if _, err := a.call(ctx, "initialize", map[string]any{"clientInfo": map[string]any{"name": "cnspec", "version": "1"}}); err != nil {
		return acp.NewSessionResponse{}, err
	}
	if err := a.write(map[string]any{"method": "initialized"}); err != nil {
		return acp.NewSessionResponse{}, err
	}
	res, err := a.call(ctx, "thread/start", map[string]any{
		"cwd": req.Cwd, "sandbox": "read-only", "approvalPolicy": "never", "ephemeral": true,
	})
	if err != nil {
		return acp.NewSessionResponse{}, err
	}
	var started struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := json.Unmarshal(res, &started); err != nil || started.Thread.ID == "" {
		return acp.NewSessionResponse{}, fmt.Errorf("codex did not start a thread")
	}
	a.mu.Lock()
	a.thread = started.Thread.ID
	a.mu.Unlock()
	return acp.NewSessionResponse{SessionId: acp.SessionId(started.Thread.ID)}, nil
}

func (a *codexAdapter) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	a.mu.Lock()
	a.nextID++
	id := a.nextID
	ch := make(chan codexResponse, 1)
	a.pending[id] = ch
	a.mu.Unlock()
	if err := a.write(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	select {
	case r := <-ch:
		if r.Error != nil {
			return nil, fmt.Errorf("codex %s: %s", method, r.Error.Message)
		}
		return r.Result, nil
	case <-a.exited:
		return nil, fmt.Errorf("codex exited: %s", a.stderr.String())
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type codexMessage struct {
	ID     *json.RawMessage `json:"id"`
	Method string           `json:"method"`
	Params json.RawMessage  `json:"params"`
	Result json.RawMessage  `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// line handles one line Codex wrote: a response, a request or a
// notification.
func (a *codexAdapter) line(m *codexMapper, line []byte) {
	var msg codexMessage
	if json.Unmarshal(line, &msg) != nil {
		return
	}
	switch {
	case msg.ID != nil && msg.Method == "":
		id, _ := strconv.Atoi(string(*msg.ID))
		a.mu.Lock()
		ch := a.pending[id]
		delete(a.pending, id)
		a.mu.Unlock()
		if ch != nil {
			ch <- codexResponse{Result: msg.Result, Error: msg.Error}
		}
	case msg.ID != nil:
		go a.serverRequest(*msg.ID, msg.Method, msg.Params)
	default:
		a.mu.Lock()
		thread := a.thread
		a.mu.Unlock()
		updates, end := m.notification(msg.Method, msg.Params)
		a.update(acp.SessionId(thread), updates)
		if end != nil {
			a.end(*end)
		}
	}
}

// serverRequest answers Codex's requests: approvals go to the user, the
// rest is refused.
func (a *codexAdapter) serverRequest(id json.RawMessage, method string, params json.RawMessage) {
	switch method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval":
		var p struct {
			ItemID  string `json:"itemId"`
			Command string `json:"command"`
			Reason  string `json:"reason"`
		}
		_ = json.Unmarshal(params, &p)
		title := p.Command
		if title == "" {
			title = strings.TrimSuffix(strings.TrimPrefix(method, "item/"), "/requestApproval")
		}
		resp, _ := a.sink.RequestPermission(context.Background(), acp.RequestPermissionRequest{
			SessionId: acp.SessionId(a.thread),
			ToolCall:  acp.ToolCallUpdate{ToolCallId: acp.ToolCallId(p.ItemID), Title: acp.PatchSet(title)},
			Options: []acp.PermissionOption{
				{OptionId: "allow", Name: "Allow once", Kind: acp.PermissionOptionKindAllowOnce},
				{OptionId: "reject", Name: "Reject", Kind: acp.PermissionOptionKindRejectOnce},
			},
		})
		decision := "decline"
		if s := resp.Outcome.Selected; s != nil && s.OptionId == "allow" {
			decision = "accept"
		}
		_ = a.write(map[string]any{"id": id, "result": map[string]any{"decision": decision}})
	default:
		_ = a.write(map[string]any{"id": id, "error": map[string]any{"code": -32601, "message": "not supported by cnspec"}})
	}
}

func (a *codexAdapter) Prompt(ctx context.Context, req acp.PromptRequest) (acp.PromptResponse, error) {
	done, err := a.begin()
	if err != nil {
		return acp.PromptResponse{}, err
	}
	a.mu.Lock()
	thread := a.thread
	a.mu.Unlock()
	res, err := a.call(ctx, "turn/start", map[string]any{
		"threadId": thread, "input": []map[string]any{{"type": "text", "text": promptText(req.Prompt)}},
	})
	if err != nil {
		a.end(turnEnd{err: err})
		return acp.PromptResponse{}, err
	}
	var started struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(res, &started)
	a.mu.Lock()
	a.turnID = started.Turn.ID
	a.mu.Unlock()
	return a.wait(ctx, done, func() { _ = a.Cancel(context.Background(), acp.CancelNotification{}) })
}

func (a *codexAdapter) Cancel(context.Context, acp.CancelNotification) error {
	a.mu.Lock()
	thread, turn := a.thread, a.turnID
	a.mu.Unlock()
	if turn == "" {
		return nil
	}
	_, err := a.call(context.Background(), "turn/interrupt", map[string]any{"threadId": thread, "turnId": turn})
	return err
}

// codexMapper turns app-server notifications into ACP updates.
type codexMapper struct{}

type codexItem struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
	Status    string          `json:"status"`
	Command   string          `json:"command"`
	Query     string          `json:"query"`
	Result    *struct {
		Content []struct{ Type, Text string } `json:"content"`
	} `json:"result"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (codexMapper) notification(method string, params json.RawMessage) ([]acp.SessionUpdate, *turnEnd) {
	switch method {
	case "item/agentMessage/delta":
		var p struct{ Delta string }
		_ = json.Unmarshal(params, &p)
		return []acp.SessionUpdate{acp.UpdateAgentMessageText(p.Delta)}, nil
	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		var p struct{ Delta string }
		_ = json.Unmarshal(params, &p)
		return []acp.SessionUpdate{acp.UpdateAgentThoughtText(p.Delta)}, nil
	case "turn/plan/updated":
		var p struct {
			Plan []struct{ Step, Status string } `json:"plan"`
		}
		_ = json.Unmarshal(params, &p)
		entries := make([]acp.PlanEntry, len(p.Plan))
		for i, s := range p.Plan {
			st := acp.PlanEntryStatusPending
			switch s.Status {
			case "inProgress":
				st = acp.PlanEntryStatusInProgress
			case "completed":
				st = acp.PlanEntryStatusCompleted
			}
			entries[i] = acp.PlanEntry{Content: s.Step, Status: st, Priority: acp.PlanEntryPriorityMedium}
		}
		return []acp.SessionUpdate{acp.UpdatePlan(entries...)}, nil
	case "item/started", "item/completed":
		var p struct{ Item codexItem }
		_ = json.Unmarshal(params, &p)
		it := p.Item
		title, kind := "", acp.ToolKindOther
		switch it.Type {
		case "mcpToolCall":
			title, kind = it.Server+": "+it.Tool, toolKind("mcp__"+it.Server+"__"+it.Tool)
		case "commandExecution":
			title, kind = it.Command, acp.ToolKindExecute
		case "webSearch":
			title, kind = "web search: "+it.Query, acp.ToolKindFetch
		case "fileChange":
			title, kind = "edit files", acp.ToolKindEdit
		case "dynamicToolCall":
			title = it.Tool
		default:
			return nil, nil // messages and reasoning arrive as deltas
		}
		if method == "item/started" {
			opts := []acp.ToolCallStartOpt{acp.WithStartKind(kind), acp.WithStartStatus(acp.ToolCallStatusInProgress)}
			if len(it.Arguments) > 0 {
				opts = append(opts, acp.WithStartRawInput(it.Arguments))
			}
			return []acp.SessionUpdate{acp.StartToolCall(acp.ToolCallId(it.ID), title, opts...)}, nil
		}
		status := acp.ToolCallStatusCompleted
		var text string
		if it.Status == "failed" || it.Status == "declined" || it.Error != nil {
			status = acp.ToolCallStatusFailed
			if it.Error != nil {
				text = it.Error.Message
			}
		}
		if it.Result != nil {
			for _, c := range it.Result.Content {
				text += c.Text
			}
		}
		opts := []acp.ToolCallUpdateOpt{acp.WithUpdateStatus(status)}
		if text != "" {
			opts = append(opts, acp.WithUpdateContent([]acp.ToolCallContent{acp.ToolContent(acp.TextBlock(text))}))
		}
		return []acp.SessionUpdate{acp.UpdateToolCall(acp.ToolCallId(it.ID), opts...)}, nil
	case "turn/completed":
		var p struct {
			Turn struct {
				Status string `json:"status"`
				Error  *struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"turn"`
		}
		_ = json.Unmarshal(params, &p)
		switch p.Turn.Status {
		case "interrupted":
			return nil, &turnEnd{stop: acp.StopReasonCancelled}
		case "failed":
			msg := "the turn failed"
			if p.Turn.Error != nil {
				msg = p.Turn.Error.Message
			}
			return nil, &turnEnd{stop: acp.StopReasonEndTurn, err: fmt.Errorf("codex: %s", msg)}
		}
		return nil, &turnEnd{stop: acp.StopReasonEndTurn}
	case "error":
		var p struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
			WillRetry bool `json:"willRetry"`
		}
		_ = json.Unmarshal(params, &p)
		if p.Error.Message != "" && !p.WillRetry {
			return []acp.SessionUpdate{acp.UpdateAgentMessageText("\n\n" + p.Error.Message + "\n")}, nil
		}
	}
	return nil, nil
}
