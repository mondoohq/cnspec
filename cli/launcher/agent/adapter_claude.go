// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

// This adapter presents Claude Code as an ACP agent. Delete this file once
// Claude Code speaks ACP itself, and start it in that mode from Agents.
//
// It runs Claude Code's print mode with streaming JSON in and out, one
// process per session, so follow-ups go to the same conversation:
//
//	claude -p --input-format stream-json --output-format stream-json
//	  --verbose --include-partial-messages --session-id <uuid>
//	  --tools "" --strict-mcp-config --mcp-config <file: cnspec only>
//	  --allowedTools mcp__cnspec --permission-mode dontAsk
//	  --no-session-persistence --restricted
//
// --tools "" removes every built-in tool (shell, edits, web), so the agent
// can only call cnspec's MCP tools, which --allowedTools pre-approves;
// dontAsk denies anything else instead of asking. --restricted ignores the
// user's and the project's settings and hooks, and the session is not
// saved to disk. A turn is interrupted
// with the control request {"subtype":"interrupt"}. The control request
// {"subtype":"initialize"}, sent first, answers with Claude Code's slash
// commands, which the adapter passes on as ACP's available commands.

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	acp "github.com/coder/acp-go-sdk"
	"github.com/google/uuid"
)

type claudeAdapter struct {
	lineProc
	session acp.SessionId
	nextReq int
}

func newClaudeAdapter(f Found, dir string, sink Sink) *claudeAdapter {
	return &claudeAdapter{lineProc: newLineProc("claude", f, dir, sink)}
}

func (a *claudeAdapter) Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{
		ProtocolVersion: ProtocolVersion,
		AgentInfo:       &acp.Implementation{Name: "claude-code (cnspec adapter)", Version: "1"},
		AuthMethods:     []acp.AuthMethod{},
	}, nil
}

// claudeArgs is the command line for a session with the given MCP servers,
// whose config it writes into dir: the bridge's environment stays off the
// command line.
func claudeArgs(session, dir string, servers []acp.McpServer) ([]string, error) {
	cfg := map[string]map[string]any{}
	var allowed []string
	for _, s := range servers {
		if s.Stdio == nil {
			continue
		}
		env := map[string]string{}
		for _, e := range s.Stdio.Env {
			env[e.Name] = e.Value
		}
		cfg[s.Stdio.Name] = map[string]any{"type": "stdio", "command": s.Stdio.Command, "args": s.Stdio.Args, "env": env}
		allowed = append(allowed, "mcp__"+s.Stdio.Name)
	}
	mcp, err := json.Marshal(map[string]any{"mcpServers": cfg})
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "claude-mcp-"+session+".json")
	if err := writeConfig(path, mcp); err != nil {
		return nil, err
	}
	slices.Sort(allowed)
	args := []string{
		"-p", "--input-format", "stream-json", "--output-format", "stream-json",
		"--verbose", "--include-partial-messages", "--session-id", session,
		"--tools", "", "--strict-mcp-config", "--mcp-config", path,
		"--permission-mode", "dontAsk", "--no-session-persistence", "--restricted",
	}
	for _, t := range allowed {
		args = append(args, "--allowedTools", t)
	}
	return args, nil
}

func (a *claudeAdapter) NewSession(_ context.Context, req acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	id := uuid.NewString()
	args, err := claudeArgs(id, a.dir, req.McpServers)
	if err != nil {
		return acp.NewSessionResponse{}, err
	}
	a.mu.Lock()
	a.session = acp.SessionId(id)
	a.mu.Unlock()
	m := &claudeMapper{}
	if err := a.start(args, func(line []byte) {
		updates, end := m.line(line)
		a.update(a.session, updates)
		if end != nil {
			a.end(*end)
		}
	}); err != nil {
		return acp.NewSessionResponse{}, err
	}
	// the answer lists the slash commands (see claudeMapper.line)
	_ = a.write(map[string]any{"type": "control_request", "request_id": claudeInitID, "request": map[string]any{"subtype": "initialize"}})
	return acp.NewSessionResponse{SessionId: a.session}, nil
}

func (a *claudeAdapter) Prompt(ctx context.Context, req acp.PromptRequest) (acp.PromptResponse, error) {
	done, err := a.begin()
	if err != nil {
		return acp.PromptResponse{}, err
	}
	if err := a.write(claudeUserMessage(promptText(req.Prompt))); err != nil {
		a.end(turnEnd{err: err})
		return acp.PromptResponse{}, err
	}
	return a.wait(ctx, done, func() { _ = a.interrupt() })
}

func claudeUserMessage(text string) map[string]any {
	return map[string]any{
		"type":    "user",
		"message": map[string]any{"role": "user", "content": []map[string]any{{"type": "text", "text": text}}},
	}
}

func (a *claudeAdapter) interrupt() error {
	a.mu.Lock()
	a.nextReq++
	id := fmt.Sprintf("cnspec-%d", a.nextReq)
	a.mu.Unlock()
	return a.write(map[string]any{"type": "control_request", "request_id": id, "request": map[string]any{"subtype": "interrupt"}})
}

func (a *claudeAdapter) Cancel(context.Context, acp.CancelNotification) error { return a.interrupt() }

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

// claudeInitID is the request id of the initialize control request.
const claudeInitID = "cnspec-init"

// claudeMapper turns Claude Code's stream-json lines into ACP updates.
type claudeMapper struct {
	tools map[string]string // tool_use id → tool name
	// blocks maps a streamed content block index to its tool_use id.
	blocks map[int]string
}

// claudeEvent is the part of a stream-json line the mapper reads.
type claudeEvent struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	Event   *struct {
		Type         string `json:"type"`
		Index        int    `json:"index"`
		ContentBlock *struct {
			Type string `json:"type"`
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"content_block"`
		Delta *struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
		} `json:"delta"`
	} `json:"event"`
	Message *struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Response *struct {
		Subtype   string `json:"subtype"`
		RequestID string `json:"request_id"`
		Response  struct {
			Commands []struct {
				Name         string `json:"name"`
				Description  string `json:"description"`
				ArgumentHint string `json:"argumentHint"`
			} `json:"commands"`
		} `json:"response"`
	} `json:"response"`
	ParentToolUseID *string  `json:"parent_tool_use_id"`
	StopReason      string   `json:"stop_reason"`
	IsError         bool     `json:"is_error"`
	Result          string   `json:"result"`
	Errors          []string `json:"errors"`
}

type claudeBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

// line maps one line; end is set when the turn ended.
func (m *claudeMapper) line(b []byte) ([]acp.SessionUpdate, *turnEnd) {
	if m.tools == nil {
		m.tools, m.blocks = map[string]string{}, map[int]string{}
	}
	var ev claudeEvent
	if err := json.Unmarshal(b, &ev); err != nil {
		return nil, nil
	}
	if ev.ParentToolUseID != nil && *ev.ParentToolUseID != "" {
		return nil, nil // a subagent's own stream
	}
	switch ev.Type {
	case "control_response":
		if r := ev.Response; r != nil && r.RequestID == claudeInitID && r.Subtype == "success" {
			cmds := []acp.AvailableCommand{}
			for _, c := range r.Response.Commands {
				ac := acp.AvailableCommand{Name: c.Name, Description: c.Description}
				if c.ArgumentHint != "" {
					ac.Input = &acp.AvailableCommandInput{Unstructured: &acp.UnstructuredCommandInput{Hint: c.ArgumentHint}}
				}
				cmds = append(cmds, ac)
			}
			return []acp.SessionUpdate{{AvailableCommandsUpdate: &acp.SessionAvailableCommandsUpdate{AvailableCommands: cmds}}}, nil
		}
	case "stream_event":
		e := ev.Event
		if e == nil {
			return nil, nil
		}
		switch e.Type {
		case "content_block_start":
			if cb := e.ContentBlock; cb != nil && (cb.Type == "tool_use" || cb.Type == "server_tool_use") {
				m.tools[cb.ID] = cb.Name
				m.blocks[e.Index] = cb.ID
				return []acp.SessionUpdate{acp.StartToolCall(acp.ToolCallId(cb.ID), toolTitle(cb.Name),
					acp.WithStartKind(toolKind(cb.Name)), acp.WithStartStatus(acp.ToolCallStatusPending))}, nil
			}
		case "content_block_delta":
			if d := e.Delta; d != nil {
				switch d.Type {
				case "text_delta":
					return []acp.SessionUpdate{acp.UpdateAgentMessageText(d.Text)}, nil
				case "thinking_delta":
					return []acp.SessionUpdate{acp.UpdateAgentThoughtText(d.Thinking)}, nil
				}
			}
		}
	case "assistant":
		// The full message repeats the streamed text; only the complete
		// tool input is new.
		var out []acp.SessionUpdate
		for _, blk := range m.blocksOf(ev) {
			if blk.Type == "tool_use" {
				out = append(out, acp.UpdateToolCall(acp.ToolCallId(blk.ID),
					acp.WithUpdateStatus(acp.ToolCallStatusInProgress), acp.WithUpdateRawInput(blk.Input)))
			}
		}
		return out, nil
	case "user":
		var out []acp.SessionUpdate
		for _, blk := range m.blocksOf(ev) {
			if blk.Type != "tool_result" {
				continue
			}
			status := acp.ToolCallStatusCompleted
			if blk.IsError {
				status = acp.ToolCallStatusFailed
			}
			out = append(out, acp.UpdateToolCall(acp.ToolCallId(blk.ToolUseID), acp.WithUpdateStatus(status),
				acp.WithUpdateContent([]acp.ToolCallContent{acp.ToolContent(acp.TextBlock(resultText(blk.Content)))})))
		}
		return out, nil
	case "result":
		switch {
		case ev.Subtype == "error_during_execution":
			// what an interrupted turn ends with
			return nil, &turnEnd{stop: acp.StopReasonCancelled}
		case ev.IsError || ev.Subtype != "success":
			msg := ev.Result
			if msg == "" && len(ev.Errors) > 0 {
				msg = ev.Errors[0]
			}
			if msg == "" {
				msg = ev.Subtype
			}
			return nil, &turnEnd{stop: acp.StopReasonEndTurn, err: fmt.Errorf("claude: %s", msg)}
		}
		return nil, &turnEnd{stop: claudeStop(ev.StopReason)}
	}
	return nil, nil
}

func (m *claudeMapper) blocksOf(ev claudeEvent) []claudeBlock {
	if ev.Message == nil {
		return nil
	}
	var blocks []claudeBlock
	if err := json.Unmarshal(ev.Message.Content, &blocks); err != nil {
		return nil // a plain string
	}
	return blocks
}

func claudeStop(s string) acp.StopReason {
	switch s {
	case "max_tokens":
		return acp.StopReasonMaxTokens
	case "refusal":
		return acp.StopReasonRefusal
	}
	return acp.StopReasonEndTurn
}

// resultText flattens a tool_result's content: a string or text blocks.
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct{ Type, Text string }
	if json.Unmarshal(raw, &blocks) == nil {
		var out string
		for _, b := range blocks {
			out += b.Text
		}
		return out
	}
	return string(raw)
}

// toolTitle names a tool call for the user: mcp__cnspec__scan becomes
// "cnspec: scan".
func toolTitle(name string) string {
	if server, tool, ok := cutMCP(name); ok {
		return server + ": " + tool
	}
	return name
}

func cutMCP(name string) (string, string, bool) {
	const p = "mcp__"
	if len(name) <= len(p) || name[:len(p)] != p {
		return "", "", false
	}
	rest := name[len(p):]
	for i := 0; i+1 < len(rest); i++ {
		if rest[i] == '_' && rest[i+1] == '_' {
			return rest[:i], rest[i+2:], true
		}
	}
	return "", "", false
}

// toolKind guesses the ACP kind of a tool from its name.
func toolKind(name string) acp.ToolKind {
	_, tool, ok := cutMCP(name)
	if !ok {
		tool = name
	}
	switch {
	case slices.Contains([]string{"search", "mql-schema-suggestion", "Grep", "Glob", "ToolSearch"}, tool):
		return acp.ToolKindSearch
	case slices.Contains([]string{"findings", "query_details", "policy_details", "version", "Read", "Skill"}, tool),
		strings.HasPrefix(tool, "mql-"):
		return acp.ToolKindRead
	case tool == "Bash" || tool == "query":
		return acp.ToolKindExecute
	case tool == "WebFetch" || tool == "WebSearch":
		return acp.ToolKindFetch
	}
	return acp.ToolKindOther
}
