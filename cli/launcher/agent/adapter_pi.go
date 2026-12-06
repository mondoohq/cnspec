// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

// This adapter presents pi (the pi coding agent CLI) as an ACP agent. pi has
// no ACP mode, and no ACP bridge for it is installed with it; it has an RPC
// mode, JSON lines on stdin and stdout (pi's docs/rpc.md, rpc-commands.md
// and json.md), which this adapter drives, one process per session:
//
//	pi --mode rpc --no-session
//	  --no-extensions -e builtin:mcp -e <file: registers cnspec's MCP server>
//	  --no-skills --no-prompt-templates --no-context-files --no-themes
//	  --no-approve --offline
//	  --no-builtin-tools --tools mcp__cnspec__*
//	  --system-prompt <file: cnspec's instructions>
//
// pi has no flag that names an MCP config file. An extension file, loaded
// with -e, registers cnspec's server for the session (pi.registerMcpServer)
// with direct exposure, so the model sees its tools without a search step;
// the server's environment stays in that private file, off the command
// line. --no-extensions turns off the user's extensions and pi's built-in
// ones but MCP, which -e builtin:mcp loads again. --no-builtin-tools and
// the --tools allowlist leave only cnspec's tools: no read, bash, edit or
// write, no codemode, no tool search, no other server's tools. pi still
// connects the servers of the user's own ~/.pi/agent/mcp.json, whose tools
// it never declares; a server named cnspec there would take precedence over
// cnspec's, so such a config is refused. Nothing is written into the user's
// pi directory: the provider and model come from it unchanged. Project
// files are ignored (--no-approve, an empty working directory), the session
// is not saved, and pi makes no startup network requests (--offline).
//
// A turn ends with agent_settled; abort stops it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	acp "github.com/coder/acp-go-sdk"
	"github.com/google/uuid"
)

const adapterPi = "pi"

type piAdapter struct {
	lineProc
	session acp.SessionId
	nextReq int
}

func newPiAdapter(f Found, dir string, sink Sink) *piAdapter {
	return &piAdapter{lineProc: newLineProc("pi", f, dir, sink)}
}

func (a *piAdapter) Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{
		ProtocolVersion: ProtocolVersion,
		AgentInfo:       &acp.Implementation{Name: "pi (cnspec adapter)", Version: "1"},
		AuthMethods:     []acp.AuthMethod{},
	}, nil
}

// piDir is pi's config directory: PI_CODING_AGENT_DIR, else ~/.pi/agent.
func piDir(home string) string {
	if d := os.Getenv("PI_CODING_AGENT_DIR"); d != "" {
		return d
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".pi", "agent")
}

// piModel is the provider and model pi uses by default, from its settings:
// "ollama/qwen3.5:4b", or "".
func piModel(home string) string {
	data, err := os.ReadFile(filepath.Join(piDir(home), "settings.json"))
	if err != nil {
		return ""
	}
	var s struct{ DefaultProvider, DefaultModel string }
	if json.Unmarshal(data, &s) != nil || s.DefaultModel == "" {
		return ""
	}
	if s.DefaultProvider == "" {
		return s.DefaultModel
	}
	return s.DefaultProvider + "/" + s.DefaultModel
}

// piServers are the MCP servers of the user's pi config.
func piServers(home string) []string {
	data, err := os.ReadFile(filepath.Join(piDir(home), "mcp.json"))
	if err != nil {
		return nil
	}
	var cfg struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return nil
	}
	var out []string
	for name := range cfg.MCPServers {
		out = append(out, name)
	}
	return out
}

// piArgs is the command line for a session with the given MCP servers;
// it writes the extension that registers them and the instructions into
// dir. others are the servers of the user's pi config.
func piArgs(session, dir string, servers []acp.McpServer, others []string, instructions string) ([]string, error) {
	var calls []string
	var allowed []string
	for _, s := range servers {
		if s.Stdio == nil {
			continue
		}
		for _, o := range others {
			// pi compares names with - and _ as the same
			if strings.ReplaceAll(o, "-", "_") == strings.ReplaceAll(s.Stdio.Name, "-", "_") {
				return nil, fmt.Errorf("pi has an MCP server named %q, which would replace cnspec's; rename it in ~/.pi/agent/mcp.json to use pi here", o)
			}
		}
		env := map[string]string{}
		for _, e := range s.Stdio.Env {
			env[e.Name] = e.Value
		}
		cfg, err := json.Marshal(map[string]any{
			"command": s.Stdio.Command, "args": s.Stdio.Args, "env": env,
			"exposure": "direct", "description": "cnspec: scan and query targets",
		})
		if err != nil {
			return nil, err
		}
		name, err := json.Marshal(s.Stdio.Name)
		if err != nil {
			return nil, err
		}
		calls = append(calls, fmt.Sprintf("  pi.registerMcpServer(%s, %s);", name, cfg))
		allowed = append(allowed, "mcp__"+strings.NewReplacer("-", "_", ".", "_").Replace(s.Stdio.Name)+"__*")
	}
	if len(allowed) == 0 {
		return nil, errors.New("pi: no MCP server for cnspec's tools")
	}
	ext := filepath.Join(dir, "pi-mcp-"+session+".js")
	src := "// cnspec ui: cnspec's tools for this session\nexport default function (pi) {\n" + strings.Join(calls, "\n") + "\n}\n"
	if err := writeConfig(ext, []byte(src)); err != nil {
		return nil, err
	}
	prompt := filepath.Join(dir, "pi-prompt-"+session+".md")
	if err := writeConfig(prompt, []byte(instructions)); err != nil {
		return nil, err
	}
	return []string{
		"--mode", "rpc", "--no-session",
		"--no-extensions", "-e", "builtin:mcp", "-e", ext,
		"--no-skills", "--no-prompt-templates", "--no-context-files", "--no-themes",
		"--no-approve", "--offline",
		"--no-builtin-tools", "--tools", strings.Join(allowed, ","),
		"--system-prompt", prompt,
	}, nil
}

func (a *piAdapter) NewSession(_ context.Context, req acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	id := uuid.NewString()
	home, _ := os.UserHomeDir()
	args, err := piArgs(id, a.dir, req.McpServers, piServers(home), Instructions(false))
	if err != nil {
		return acp.NewSessionResponse{}, err
	}
	a.mu.Lock()
	a.session = acp.SessionId(id)
	a.mu.Unlock()
	m := &piMapper{}
	if err := a.start(args, func(line []byte) {
		updates, end, reply := m.line(line)
		if reply != nil {
			_ = a.write(reply)
		}
		a.update(a.session, updates)
		if end != nil {
			a.end(*end)
		}
	}); err != nil {
		return acp.NewSessionResponse{}, err
	}
	return acp.NewSessionResponse{SessionId: a.session}, nil
}

func (a *piAdapter) Prompt(ctx context.Context, req acp.PromptRequest) (acp.PromptResponse, error) {
	done, err := a.begin()
	if err != nil {
		return acp.PromptResponse{}, err
	}
	a.mu.Lock()
	a.nextReq++
	id := fmt.Sprintf("cnspec-%d", a.nextReq)
	a.mu.Unlock()
	if err := a.write(map[string]any{"id": id, "type": "prompt", "message": promptText(req.Prompt)}); err != nil {
		a.end(turnEnd{err: err})
		return acp.PromptResponse{}, err
	}
	return a.wait(ctx, done, func() { _ = a.abort() })
}

func (a *piAdapter) abort() error { return a.write(map[string]any{"type": "abort"}) }

func (a *piAdapter) Cancel(context.Context, acp.CancelNotification) error { return a.abort() }

// piMapper turns pi's RPC records into ACP updates.
type piMapper struct {
	mu      sync.Mutex
	started map[string]bool // tool calls announced
	err     string          // the last assistant error of the turn
	warn    string          // the last warning pi notified
}

type piEvent struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Command string `json:"command"`
	Success *bool  `json:"success"`
	Error   string `json:"error"`
	// extension UI
	Method     string `json:"method"`
	NotifyType string `json:"notifyType"`
	// message: the notice's text, or message_end's message
	Message json.RawMessage `json:"message"`
	// message_update
	Update *struct {
		Type     string `json:"type"`
		Delta    string `json:"delta"`
		ID       string `json:"id"`
		ToolName string `json:"toolName"`
		ToolCall *struct {
			ID        string          `json:"id"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		} `json:"toolCall"`
	} `json:"assistantMessageEvent"`
	// tool execution
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Args       json.RawMessage `json:"args"`
	Result     *struct {
		Content json.RawMessage `json:"content"`
	} `json:"result"`
	IsError bool `json:"isError"`
	// agent_settled
	Aborted bool `json:"aborted"`
	// auto_retry_end
	FinalError string `json:"finalError"`
}

// piDialogs are the extension UI requests that wait for an answer.
var piDialogs = map[string]bool{"select": true, "confirm": true, "input": true, "editor": true}

// line maps one record; end is set when the turn ended, reply is a
// record to send back.
func (m *piMapper) line(b []byte) (updates []acp.SessionUpdate, end *turnEnd, reply map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.started == nil {
		m.started = map[string]bool{}
	}
	var ev piEvent
	if err := json.Unmarshal(b, &ev); err != nil {
		return nil, nil, nil
	}
	start := func(id, name string) {
		if id == "" || m.started[id] {
			return
		}
		m.started[id] = true
		updates = append(updates, acp.StartToolCall(acp.ToolCallId(id), toolTitle(name),
			acp.WithStartKind(toolKind(name)), acp.WithStartStatus(acp.ToolCallStatusPending)))
	}
	switch ev.Type {
	case "response":
		if ev.Command == "prompt" && ev.Success != nil && !*ev.Success {
			return nil, &turnEnd{stop: acp.StopReasonEndTurn, err: fmt.Errorf("pi: %s", ev.Error)}, nil
		}
	case "extension_ui_request":
		if piDialogs[ev.Method] { // nobody here to answer: no
			return nil, nil, map[string]any{"type": "extension_ui_response", "id": ev.ID, "cancelled": true}
		}
		var text string
		if ev.Method == "notify" && (ev.NotifyType == "warning" || ev.NotifyType == "error") && json.Unmarshal(ev.Message, &text) == nil {
			m.warn = text
		}
	case "message_update":
		u := ev.Update
		if u == nil {
			break
		}
		switch u.Type {
		case "text_delta":
			updates = append(updates, acp.UpdateAgentMessageText(u.Delta))
		case "thinking_delta":
			updates = append(updates, acp.UpdateAgentThoughtText(u.Delta))
		case "toolcall_start":
			start(u.ID, u.ToolName)
		case "toolcall_end":
			if tc := u.ToolCall; tc != nil {
				start(tc.ID, tc.Name)
				updates = append(updates, acp.UpdateToolCall(acp.ToolCallId(tc.ID),
					acp.WithUpdateStatus(acp.ToolCallStatusInProgress), acp.WithUpdateRawInput(tc.Arguments)))
			}
		}
	case "message_end":
		var msg struct{ Role, StopReason, ErrorMessage string }
		if json.Unmarshal(ev.Message, &msg) == nil && msg.Role == "assistant" && msg.StopReason == "error" {
			m.err = msg.ErrorMessage
		}
	case "tool_execution_start":
		start(ev.ToolCallID, ev.ToolName)
	case "tool_execution_end":
		start(ev.ToolCallID, ev.ToolName)
		status := acp.ToolCallStatusCompleted
		if ev.IsError {
			status = acp.ToolCallStatusFailed
		}
		var text string
		if ev.Result != nil {
			text = resultText(ev.Result.Content)
		}
		updates = append(updates, acp.UpdateToolCall(acp.ToolCallId(ev.ToolCallID), acp.WithUpdateStatus(status),
			acp.WithUpdateContent([]acp.ToolCallContent{acp.ToolContent(acp.TextBlock(text))})))
	case "auto_retry_end":
		if ev.FinalError != "" {
			m.err = ev.FinalError
		}
	case "agent_settled":
		e := &turnEnd{stop: acp.StopReasonEndTurn}
		switch {
		case ev.Aborted:
			e.stop = acp.StopReasonCancelled
		case m.err != "":
			msg := m.err
			if m.warn != "" {
				msg += " (" + m.warn + ")"
			}
			e.err = fmt.Errorf("pi: %s", msg)
		}
		m.err, m.started = "", map[string]bool{}
		return updates, e, nil
	}
	return updates, nil, nil
}
