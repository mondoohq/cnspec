// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	acp "github.com/coder/acp-go-sdk"
)

// claudeGatedTools are the built-in tools a GatedTools session gets.
// Everything else (web fetch and search, subagents, notebooks) is left out,
// so every action is one the client's permission policy knows how to judge.
var claudeGatedTools = []string{"Bash", "Read", "Edit", "Write", "Grep", "Glob"}

// claudeSkill is the tool that loads one of the session's own skills. An
// agent definition can add it in either mode: it only reads the skills the
// definition names.
const claudeSkill = "Skill"

// claudeStructuredOutput is the tool the CLI gives the model to answer with
// when --json-schema is set. It only carries the answer, so the adapter
// allows it without asking the client and reports the answer as the turn's
// final message instead of as a tool call.
const claudeStructuredOutput = "StructuredOutput"

// claudeAgentFields are the agent definition fields the Claude adapter applies.
var claudeAgentFields = []string{"name", "description", "prompt", "tools", "model", "maxTurns", "outputSchema", "skills"}

// claudeGateHook is the id of the PreToolUse hook the adapter registers for
// every tool. The CLI auto-approves some calls without asking its permission
// handler (shell commands it classes as read-only, such as `echo`), even with
// --restricted; the hook answers "ask" for every call, which sends each one
// to can_use_tool and so to the ACP client.
const claudeGateHook = "acp-permission-gate"

// claudeSkillSettings keep the CLI from running the shell commands a SKILL.md
// embeds (!`command` and "```!" blocks) when it loads the skill: it asks for no
// permission for the ones it classes as read-only.
const claudeSkillSettings = `{"disableSkillShellExecution":true}`

// claudeNoMentions, in the CLI's environment, keeps it from reading the files
// a prompt mentions as @path. It is set for NoTools, where a session reads no
// files. Measured on Claude Code 2.1.357.
const claudeNoMentions = "CLAUDE_CODE_DISABLE_FILE_MENTIONS=1"

// claudeInitTimeout bounds the CLI's answer to the initialize control request.
const claudeInitTimeout = 60 * time.Second

// Claude is an ACP agent backed by the Claude Code CLI in its two-way
// stream-json mode: prompts go to its stdin as user messages, its events come
// back on stdout, streamed as they are generated, and with
// `--permission-prompt-tool stdio` it asks before every tool call, which the
// adapter answers itself (the answer for StructuredOutput and for trusted MCP
// tools) or forwards as session/request_permission.
//
// The CLI is started with `--restricted --strict-mcp-config`, so the user's
// settings, hooks and MCP servers neither approve nor run anything: the
// client's answer is the only gate. --tools limits the built-in tools to the
// session's (none for NoTools), and --mcp-config, a private file, holds the
// session's MCP servers, so their environment stays off the command line.
//
// Each ACP session is one CLI process, started with the session and kept for
// its turns; its session id is the CLI's (`--session-id`), so a later process
// continues it with `--resume`. An Ephemeral session is not saved
// (`--no-session-persistence`).
type Claude struct {
	base[*claudeSession]
}

var _ Adapter = (*Claude)(nil)

// NewClaude returns the Claude Code adapter.
func NewClaude(opts Options) *Claude {
	return &Claude{base: newBase[*claudeSession](ClaudeCode, opts)}
}

// defaultTools are a session's built-in tools without an agent definition.
func (c *Claude) defaultTools() []string {
	if c.opts.Tools == GatedTools {
		return claudeGatedTools
	}
	return nil
}

// Initialize implements acp.Agent.
func (c *Claude) Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
	return c.initialize(claudeAgentFields), nil
}

// NewSession implements acp.Agent: it starts the session's CLI.
func (c *Claude) NewSession(ctx context.Context, p acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	if err := checkCwd(p.Cwd); err != nil {
		return acp.NewSessionResponse{}, err
	}
	servers, err := stdioServers(p.McpServers)
	if err != nil {
		return acp.NewSessionResponse{}, err
	}
	def, err := parseAgentDef(p.Meta, claudeToolNames(c.opts.Tools))
	if err != nil {
		return acp.NewSessionResponse{}, err
	}
	id, err := newUUID()
	if err != nil {
		return acp.NewSessionResponse{}, err
	}
	s := c.newSession(acp.SessionId(id), p.Cwd, servers, def, false)
	if err := s.start(ctx); err != nil {
		s.close()
		return acp.NewSessionResponse{}, err
	}
	c.add(s.id, s)
	return acp.NewSessionResponse{SessionId: s.id}, nil
}

// ResumeSession implements acp.Agent: the next prompt starts the CLI with
// `--resume`, which continues the conversation from the CLI's own record.
func (c *Claude) ResumeSession(_ context.Context, p acp.ResumeSessionRequest) (acp.ResumeSessionResponse, error) {
	if c.opts.Ephemeral {
		return acp.ResumeSessionResponse{}, errEphemeral()
	}
	if err := checkCwd(p.Cwd); err != nil {
		return acp.ResumeSessionResponse{}, err
	}
	if !isUUID(string(p.SessionId)) {
		return acp.ResumeSessionResponse{}, acp.NewInvalidParams(map[string]any{"error": "not a Claude session id", "sessionId": p.SessionId})
	}
	servers, err := stdioServers(p.McpServers)
	if err != nil {
		return acp.ResumeSessionResponse{}, err
	}
	// The CLI does not keep the agent definition: a client that wants it
	// again sends it again.
	def, err := parseAgentDef(p.Meta, claudeToolNames(c.opts.Tools))
	if err != nil {
		return acp.ResumeSessionResponse{}, err
	}
	if old, ok := c.remove(p.SessionId); ok {
		old.close()
	}
	s := c.newSession(p.SessionId, p.Cwd, servers, def, true)
	c.add(s.id, s)
	return acp.ResumeSessionResponse{}, nil
}

func (c *Claude) newSession(id acp.SessionId, cwd string, servers []acp.McpServerStdio, def *AgentDefinition, resume bool) *claudeSession {
	s := &claudeSession{owner: c, id: id, cwd: cwd, servers: servers, def: def, resume: resume}
	s.life, s.end = context.WithCancel(context.Background())
	return s
}

// Cancel implements acp.Agent: it interrupts the session's running turn.
func (c *Claude) Cancel(_ context.Context, p acp.CancelNotification) error {
	if s, err := c.get(p.SessionId); err == nil {
		s.interrupt()
	}
	return nil
}

// Prompt implements acp.Agent: it sends the prompt to the session's CLI and
// reports the turn's events until the CLI's result.
func (c *Claude) Prompt(ctx context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
	s, err := c.get(p.SessionId)
	if err != nil {
		return acp.PromptResponse{}, err
	}
	text, err := promptText(p.Prompt)
	if err != nil {
		return acp.PromptResponse{}, err
	}
	return s.prompt(ctx, text)
}

// claudeSession is one ACP session and the CLI process serving it.
type claudeSession struct {
	owner   *Claude
	id      acp.SessionId
	cwd     string
	servers []acp.McpServerStdio
	def     *AgentDefinition
	// life ends when the session closes; requests to the client use it, so
	// none outlives the session.
	life context.Context
	end  context.CancelFunc

	turn sync.Mutex // one prompt at a time

	mu      sync.Mutex
	resume  bool   // start the CLI with --resume instead of --session-id
	tmp     string // the session's temporary directory, if any
	proc    *proc
	pending map[string]chan claudeControlResponse
	events  chan claudeEvent // the running turn's events; nil between turns
	turnEnd chan struct{}    // closed when the running turn stops reading events

	cancelled atomic.Bool
	reqSeq    atomic.Int64
}

func (s *claudeSession) dir() string { return s.cwd }

func (s *claudeSession) stopped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.proc != nil && !s.proc.running()
}

// claudeEvent is one line of the CLI's stream-json output.
type claudeEvent struct {
	Type            string          `json:"type"`
	Subtype         string          `json:"subtype"`
	RequestID       string          `json:"request_id"`
	Request         json.RawMessage `json:"request"`
	Response        json.RawMessage `json:"response"`
	Message         json.RawMessage `json:"message"`
	Event           json.RawMessage `json:"event"`
	ParentToolUseID *string         `json:"parent_tool_use_id"`
	Result          string          `json:"result"`
	Errors          []string        `json:"errors"`
	IsError         bool            `json:"is_error"`
	StopReason      string          `json:"stop_reason"`
	CostUSD         float64         `json:"total_cost_usd"`
	SessionID       string          `json:"session_id"`

	DurationMs    int64           `json:"duration_ms"`
	DurationAPIMs int64           `json:"duration_api_ms"`
	NumTurns      int             `json:"num_turns"`
	Usage         *claudeUsage    `json:"usage"`
	Structured    json.RawMessage `json:"structured_output"`
}

// claudeUsage is a result event's token usage. Claude's buckets already do
// not overlap.
type claudeUsage struct {
	InputTokens         int64 `json:"input_tokens"`
	OutputTokens        int64 `json:"output_tokens"`
	CacheReadTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationTokens int64 `json:"cache_creation_input_tokens"`
}

func (u *claudeUsage) acp() *acp.Usage {
	if u == nil {
		return nil
	}
	return usage(u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheCreationTokens, nil)
}

type claudeControlResponse struct {
	Subtype   string          `json:"subtype"`
	RequestID string          `json:"request_id"`
	Response  json.RawMessage `json:"response"`
	Error     string          `json:"error"`
}

// ensureTmp creates the session's temporary directory. Called with s.mu held.
func (s *claudeSession) ensureTmp() (string, error) {
	if s.tmp == "" {
		dir, err := s.owner.opts.tempDir(ClaudeCode)
		if err != nil {
			return "", err
		}
		s.tmp = dir
	}
	return s.tmp, nil
}

// argv is the CLI invocation for the session. Called with s.mu held.
func (s *claudeSession) argv() ([]string, error) {
	opts := s.owner.opts
	args := opts.command("claude")
	args = append(args,
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--include-partial-messages",
		"--permission-prompt-tool", "stdio",
		"--permission-mode", "default",
		"--restricted",
		"--strict-mcp-config",
	)
	if len(s.servers) > 0 {
		path, err := s.mcpConfig()
		if err != nil {
			return nil, err
		}
		args = append(args, "--mcp-config", path)
	}
	if opts.Ephemeral {
		args = append(args, "--no-session-persistence")
	}
	extra, err := s.agentArgs()
	if err != nil {
		return nil, err
	}
	args = append(args, extra...)
	if s.resume {
		return append(args, "--resume", string(s.id)), nil
	}
	return append(args, "--session-id", string(s.id)), nil
}

// mcpConfig writes the session's MCP servers into a private file.
func (s *claudeSession) mcpConfig() (string, error) {
	dir, err := s.ensureTmp()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "mcp.json")
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	cfg := map[string]any{}
	for _, srv := range s.servers {
		args := srv.Args
		if args == nil {
			args = []string{}
		}
		cfg[srv.Name] = map[string]any{"type": "stdio", "command": srv.Command, "args": args, "env": envMap(srv.Env)}
	}
	data, err := json.Marshal(map[string]any{"mcpServers": cfg})
	if err != nil {
		return "", err
	}
	return path, writePrivate(path, data)
}

// agentArgs are the flags of the session's agent definition, and the default
// tool list without one. A definition adds to the invocation, and only
// narrows: the tool list, the model, a turn limit, an output schema, and a
// plugin holding nothing but the session's skills. Called with s.mu held.
func (s *claudeSession) agentArgs() ([]string, error) {
	d := s.def
	if d == nil {
		return []string{"--tools", strings.Join(s.owner.defaultTools(), ",")}, nil
	}
	tools := s.owner.defaultTools()
	if d.Tools != nil {
		tools = *d.Tools
	}
	desc := d.Description
	if desc == "" {
		desc = d.Name
	}
	agent := map[string]any{"description": desc, "prompt": d.Prompt}
	if len(s.servers) == 0 {
		// An agent's tool list also limits the tool the answer comes
		// through. With MCP servers it is left out, so the agent keeps their
		// tools; --tools still limits the built-in ones.
		agentTools := slices.Clone(tools)
		if agentTools == nil {
			agentTools = []string{}
		}
		if len(d.OutputSchema) > 0 {
			agentTools = append(agentTools, claudeStructuredOutput)
		}
		agent["tools"] = agentTools
	}
	if d.Model != "" {
		agent["model"] = d.Model
	}
	dir, err := s.ensureTmp()
	if err != nil {
		return nil, err
	}
	// A file keeps a long prompt off the command line.
	agents, err := json.Marshal(map[string]any{d.Name: agent})
	if err != nil {
		return nil, err
	}
	agentsFile := filepath.Join(dir, "agents.json")
	_ = os.Remove(agentsFile)
	if err := writePrivate(agentsFile, agents); err != nil {
		return nil, err
	}
	args := []string{
		"--tools", strings.Join(tools, ","),
		"--agents", agentsFile,
		"--agent", d.Name,
	}
	if d.Model != "" {
		args = append(args, "--model", d.Model)
	}
	if d.MaxTurns > 0 {
		// The CLI does not apply an agent's own maxTurns to the main agent.
		args = append(args, "--max-turns", strconv.Itoa(d.MaxTurns))
	}
	if len(d.OutputSchema) > 0 {
		args = append(args, "--json-schema", string(d.OutputSchema))
	}
	if d.Skills != nil {
		plugin := filepath.Join(dir, skillsPlugin)
		if _, err := os.Stat(plugin); err != nil {
			if plugin, err = buildSkillsPlugin(dir, d.Skills); err != nil {
				return nil, err
			}
		}
		args = append(args, "--plugin-dir", plugin, "--settings", claudeSkillSettings)
	}
	return args, nil
}

// close stops the CLI and removes the session's temporary directory.
func (s *claudeSession) close() {
	if s.end != nil {
		s.end()
	}
	s.mu.Lock()
	p := s.proc
	s.mu.Unlock()
	p.stop(s.owner.opts.stopTimeout())
	s.mu.Lock()
	dir := s.tmp
	s.tmp = ""
	s.mu.Unlock()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}

// start starts the CLI, if it is not running, and initializes it. A CLI that
// exited between turns is started again, continuing the session, unless the
// session is not saved.
func (s *claudeSession) start(ctx context.Context) error {
	s.mu.Lock()
	if s.proc != nil {
		if s.proc.running() {
			s.mu.Unlock()
			return nil
		}
		if s.owner.opts.Ephemeral {
			note := s.proc.stderrNote()
			s.mu.Unlock()
			return fmt.Errorf("the claude CLI exited%s", note)
		}
		s.proc, s.resume = nil, true
	}
	argv, err := s.argv()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	s.pending = map[string]chan claudeControlResponse{}
	cmd := s.owner.opts.exec(argv, s.cwd)
	if s.owner.opts.Tools == NoTools {
		cmd.Env = append(cmd.Environ(), claudeNoMentions)
	}
	p, err := startProc(cmd, s.owner.opts.Trace, s.dispatch, nil)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	s.proc = p
	s.mu.Unlock()

	initCtx, cancel := context.WithTimeout(ctx, claudeInitTimeout)
	defer cancel()
	hooks := map[string]any{"PreToolUse": []any{map[string]any{"matcher": ".*", "hookCallbackIds": []string{claudeGateHook}}}}
	resp, err := s.control(initCtx, map[string]any{"subtype": "initialize", "hooks": hooks})
	if err != nil {
		p.stop(s.owner.opts.stopTimeout())
		return fmt.Errorf("initialize the claude CLI: %w%s", err, p.stderrNote())
	}
	if cmds := claudeCommands(resp); cmds != nil {
		// after session/new answered, so the client knows the session
		go s.update(context.Background(), acp.SessionUpdate{AvailableCommandsUpdate: &acp.SessionAvailableCommandsUpdate{AvailableCommands: cmds}})
	}
	return nil
}

// claudeCommands are the slash commands in the answer to initialize, as
// ACP's available commands; nil when it lists none.
func claudeCommands(resp json.RawMessage) []acp.AvailableCommand {
	var r struct {
		Commands []struct {
			Name         string `json:"name"`
			Description  string `json:"description"`
			ArgumentHint string `json:"argumentHint"`
		} `json:"commands"`
	}
	if json.Unmarshal(resp, &r) != nil || len(r.Commands) == 0 {
		return nil
	}
	cmds := []acp.AvailableCommand{}
	for _, c := range r.Commands {
		ac := acp.AvailableCommand{Name: c.Name, Description: c.Description}
		if c.ArgumentHint != "" {
			ac.Input = &acp.AvailableCommandInput{Unstructured: &acp.UnstructuredCommandInput{Hint: c.ArgumentHint}}
		}
		cmds = append(cmds, ac)
	}
	return cmds
}

// dispatch handles one line of the CLI's output: control traffic is answered
// here; stream events go to the running turn.
func (s *claudeSession) dispatch(line []byte) {
	var ev claudeEvent
	if json.Unmarshal(line, &ev) != nil {
		return
	}
	switch ev.Type {
	case "control_response":
		var resp claudeControlResponse
		if json.Unmarshal(ev.Response, &resp) != nil {
			return
		}
		s.mu.Lock()
		ch := s.pending[resp.RequestID]
		delete(s.pending, resp.RequestID)
		s.mu.Unlock()
		if ch != nil {
			ch <- resp
		}
	case "control_request":
		go s.answer(ev.RequestID, ev.Request)
	default:
		s.mu.Lock()
		ch, done := s.events, s.turnEnd
		s.mu.Unlock()
		if ch == nil {
			return // nothing is running a turn
		}
		select {
		case ch <- ev:
		case <-done:
		}
	}
}

// control sends a control request to the CLI and waits for its response.
func (s *claudeSession) control(ctx context.Context, request map[string]any) (json.RawMessage, error) {
	id := fmt.Sprintf("acp-%d", s.reqSeq.Add(1))
	ch := make(chan claudeControlResponse, 1)
	s.mu.Lock()
	p := s.proc
	if s.pending == nil {
		s.pending = map[string]chan claudeControlResponse{}
	}
	s.pending[id] = ch
	s.mu.Unlock()
	defer func() { // a request that got no response is not waited for again
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
	}()
	if p == nil {
		return nil, errors.New("the claude CLI is not running")
	}
	if err := p.send(map[string]any{"type": "control_request", "request_id": id, "request": request}); err != nil {
		return nil, err
	}
	select {
	case resp := <-ch:
		if resp.Subtype != "success" {
			return nil, fmt.Errorf("claude CLI: %s", resp.Error)
		}
		return resp.Response, nil
	case <-p.exited:
		return nil, errors.New("the claude CLI exited")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *claudeSession) send(v any) error {
	s.mu.Lock()
	p := s.proc
	s.mu.Unlock()
	if p == nil {
		return errors.New("the claude CLI is not running")
	}
	return p.send(v)
}

func (s *claudeSession) respond(id string, response map[string]any) {
	_ = s.send(map[string]any{"type": "control_response", "response": response})
}

// answer replies to a control request from the CLI. The gate hook answers
// "ask", and can_use_tool becomes session/request_permission, except for the
// structured answer and trusted MCP tools; anything else is refused, since
// the adapter registers no other hook and no SDK MCP server.
func (s *claudeSession) answer(id string, raw json.RawMessage) {
	var req struct {
		Subtype    string          `json:"subtype"`
		CallbackID string          `json:"callback_id"`
		ToolName   string          `json:"tool_name"`
		Input      json.RawMessage `json:"input"`
		ToolUseID  string          `json:"tool_use_id"`
	}
	_ = json.Unmarshal(raw, &req)
	if req.Subtype == "hook_callback" && req.CallbackID == claudeGateHook {
		s.respond(id, map[string]any{"subtype": "success", "request_id": id, "response": map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":            "PreToolUse",
				"permissionDecision":       "ask",
				"permissionDecisionReason": "the ACP client decides",
			},
		}})
		return
	}
	if req.Subtype != "can_use_tool" {
		s.respond(id, map[string]any{"subtype": "error", "request_id": id, "error": "not supported by this ACP adapter: " + req.Subtype})
		return
	}
	var allow bool
	why := refused
	switch {
	case req.ToolName == claudeStructuredOutput && s.def != nil && len(s.def.OutputSchema) > 0:
		allow = true
	case trusted(s.owner.opts, s.servers, req.ToolName):
		allow = true
	default:
		info := describeClaudeTool(req.ToolName, req.Input, s.cwd)
		allow, why = ask(s.life, s.owner.conn(), s.id, acp.ToolCallUpdate{
			ToolCallId: acp.ToolCallId(req.ToolUseID),
			Title:      acp.PatchSet(info.title),
			Name:       acp.PatchSet(req.ToolName),
			Kind:       acp.PatchSet(info.kind),
			Status:     acp.PatchSet(acp.ToolCallStatusPending),
			Locations:  acp.PatchSet(info.locations),
			RawInput:   acp.PatchSet(rawOrEmpty(req.Input)),
		})
	}
	var decision map[string]any
	if allow {
		input := req.Input
		if len(input) == 0 {
			input = json.RawMessage("{}")
		}
		decision = map[string]any{"behavior": "allow", "updatedInput": input}
		if req.ToolUseID != "" && req.ToolName != claudeStructuredOutput {
			s.update(s.life, acp.UpdateToolCall(acp.ToolCallId(req.ToolUseID), acp.WithUpdateStatus(acp.ToolCallStatusInProgress)))
		}
	} else {
		decision = map[string]any{"behavior": "deny", "message": why}
	}
	s.respond(id, map[string]any{"subtype": "success", "request_id": id, "response": decision})
}

// interrupt asks the CLI to stop the running turn; it then ends the turn with
// a result, which Prompt reports as cancelled.
func (s *claudeSession) interrupt() {
	s.mu.Lock()
	running := s.events != nil
	s.mu.Unlock()
	if !running {
		return
	}
	s.cancelled.Store(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = s.control(ctx, map[string]any{"subtype": "interrupt"})
	}()
}

// claudeTurn is what a running turn has seen so far.
type claudeTurn struct {
	message  string          // the id of the message being streamed, or the last one
	streamed map[string]bool // messages whose text and thinking were streamed
	tools    map[string]bool // tool calls reported
}

// prompt runs one turn.
func (s *claudeSession) prompt(ctx context.Context, text string) (acp.PromptResponse, error) {
	s.turn.Lock()
	defer s.turn.Unlock()
	s.cancelled.Store(false)
	if err := s.start(ctx); err != nil {
		return acp.PromptResponse{}, err
	}
	events, done := make(chan claudeEvent, 256), make(chan struct{})
	s.mu.Lock()
	p := s.proc
	s.events, s.turnEnd = events, done
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.events, s.turnEnd = nil, nil
		s.mu.Unlock()
		close(done)
	}()
	if err := p.send(map[string]any{
		"type":    "user",
		"message": map[string]any{"role": "user", "content": text},
	}); err != nil {
		return acp.PromptResponse{}, err
	}
	stopWatch := context.AfterFunc(ctx, s.interrupt)
	defer stopWatch()

	t := &claudeTurn{streamed: map[string]bool{}, tools: map[string]bool{}}
	for {
		select {
		case ev := <-events:
			if ev.ParentToolUseID != nil && *ev.ParentToolUseID != "" {
				continue // a subagent's own stream
			}
			switch ev.Type {
			case "stream_event":
				s.reportStream(ctx, t, ev.Event)
			case "assistant":
				s.reportAssistant(ctx, t, ev.Message)
			case "user":
				s.reportToolResults(ctx, t, ev.Message)
			case "result":
				return s.result(ctx, t, ev)
			}
		case <-p.exited:
			if s.cancelled.Load() {
				return acp.PromptResponse{StopReason: acp.StopReasonCancelled}, nil
			}
			return acp.PromptResponse{}, fmt.Errorf("the claude CLI exited before the turn ended%s", p.stderrNote())
		}
	}
}

// result ends the turn with the CLI's result event. A structured answer is
// a message of its own, after the turn's last one.
func (s *claudeSession) result(ctx context.Context, t *claudeTurn, ev claudeEvent) (acp.PromptResponse, error) {
	if ev.CostUSD > 0 {
		s.update(ctx, acp.SessionUpdate{UsageUpdate: &acp.SessionUsageUpdate{
			Cost: &acp.Cost{Amount: ev.CostUSD, Currency: "USD"},
		}})
	}
	resp, err := s.stopReason(ev)
	if err != nil {
		return resp, err
	}
	if len(ev.Structured) > 0 && string(ev.Structured) != "null" && ev.Result != "" {
		s.update(ctx, messageText("answer-"+t.message, ev.Result))
	}
	resp.Usage = ev.Usage.acp()
	resp.Meta = runMeta(ev.DurationMs, ev.DurationAPIMs, ev.NumTurns)
	return resp, nil
}

func (s *claudeSession) stopReason(ev claudeEvent) (acp.PromptResponse, error) {
	switch {
	case s.cancelled.Load():
		return acp.PromptResponse{StopReason: acp.StopReasonCancelled}, nil
	case ev.Subtype == "error_max_turns":
		return acp.PromptResponse{StopReason: acp.StopReasonMaxTurnRequests}, nil
	case ev.IsError || (ev.Subtype != "" && ev.Subtype != "success"):
		msg := strings.TrimSpace(ev.Result)
		if msg == "" && len(ev.Errors) > 0 {
			msg = ev.Errors[0]
		}
		if msg == "" {
			msg = ev.Subtype
		}
		return acp.PromptResponse{}, acp.NewInternalError(map[string]any{"error": "claude: " + msg})
	case ev.StopReason == "max_tokens":
		return acp.PromptResponse{StopReason: acp.StopReasonMaxTokens}, nil
	case ev.StopReason == "refusal":
		return acp.PromptResponse{StopReason: acp.StopReasonRefusal}, nil
	}
	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
}

func (s *claudeSession) update(ctx context.Context, u acp.SessionUpdate) {
	if c := s.owner.conn(); c != nil {
		_ = c.SessionUpdate(ctx, acp.SessionNotification{SessionId: s.id, Update: u})
	}
}

// reportStream reports a streamed event: text and thinking as they come, and
// a tool call as soon as it starts, by name.
func (s *claudeSession) reportStream(ctx context.Context, t *claudeTurn, raw json.RawMessage) {
	var e struct {
		Type    string `json:"type"`
		Message *struct {
			ID string `json:"id"`
		} `json:"message"`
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
	}
	if json.Unmarshal(raw, &e) != nil {
		return
	}
	switch e.Type {
	case "message_start":
		if e.Message != nil {
			t.message = e.Message.ID
		}
	case "content_block_start":
		if cb := e.ContentBlock; cb != nil && cb.Type == "tool_use" && cb.Name != claudeStructuredOutput && !t.tools[cb.ID] {
			t.tools[cb.ID] = true
			info := describeClaudeTool(cb.Name, nil, s.cwd)
			s.update(ctx, acp.StartToolCall(acp.ToolCallId(cb.ID), info.title,
				acp.WithStartName(cb.Name), acp.WithStartKind(info.kind), acp.WithStartStatus(acp.ToolCallStatusPending)))
		}
	case "content_block_delta":
		if d := e.Delta; d != nil {
			switch {
			case d.Type == "text_delta" && d.Text != "":
				t.streamed[t.message] = true
				s.update(ctx, messageText(t.message, d.Text))
			case d.Type == "thinking_delta" && d.Thinking != "":
				t.streamed[t.message] = true
				s.update(ctx, thoughtText(t.message, d.Thinking))
			}
		}
	}
}

type claudeBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

// decodeMessage reads a message's id and content blocks.
func decodeMessage(message json.RawMessage) (string, []claudeBlock) {
	var m struct {
		ID      string          `json:"id"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(message, &m) != nil {
		return "", nil
	}
	var blocks []claudeBlock
	if json.Unmarshal(m.Content, &blocks) == nil {
		return m.ID, blocks
	}
	var text string
	if json.Unmarshal(m.Content, &text) == nil && text != "" {
		return m.ID, []claudeBlock{{Type: "text", Text: text}}
	}
	return m.ID, nil
}

// reportAssistant reports an assistant message: its text and thinking unless
// they were streamed, and each tool call with its complete input.
func (s *claudeSession) reportAssistant(ctx context.Context, t *claudeTurn, message json.RawMessage) {
	id, blocks := decodeMessage(message)
	if id != "" {
		t.message = id
	}
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if b.Text != "" && !t.streamed[id] {
				s.update(ctx, messageText(id, b.Text))
			}
		case "thinking":
			if b.Thinking != "" && !t.streamed[id] {
				s.update(ctx, thoughtText(id, b.Thinking))
			}
		case "tool_use":
			if b.Name == claudeStructuredOutput {
				continue // the answer, reported from the result
			}
			info := describeClaudeTool(b.Name, b.Input, s.cwd)
			if t.tools[b.ID] {
				s.update(ctx, acp.UpdateToolCall(acp.ToolCallId(b.ID),
					acp.WithUpdateTitle(info.title),
					acp.WithUpdateLocations(info.locations),
					acp.WithUpdateRawInput(rawOrEmpty(b.Input)),
				))
				continue
			}
			t.tools[b.ID] = true
			s.update(ctx, acp.StartToolCall(acp.ToolCallId(b.ID), info.title,
				acp.WithStartName(b.Name),
				acp.WithStartKind(info.kind),
				acp.WithStartStatus(acp.ToolCallStatusPending),
				acp.WithStartLocations(info.locations),
				acp.WithStartRawInput(rawOrEmpty(b.Input)),
			))
		}
	}
}

// reportToolResults reports the end of each tool call a user message answers.
func (s *claudeSession) reportToolResults(ctx context.Context, t *claudeTurn, message json.RawMessage) {
	_, blocks := decodeMessage(message)
	for _, b := range blocks {
		if b.Type != "tool_result" || b.ToolUseID == "" || !t.tools[b.ToolUseID] {
			continue
		}
		status := acp.ToolCallStatusCompleted
		if b.IsError {
			status = acp.ToolCallStatusFailed
		}
		opts := []acp.ToolCallUpdateOpt{acp.WithUpdateStatus(status)}
		if text := resultText(b.Content); text != "" {
			opts = append(opts, acp.WithUpdateContent([]acp.ToolCallContent{acp.ToolContent(acp.TextBlock(text))}))
		}
		s.update(ctx, acp.UpdateToolCall(acp.ToolCallId(b.ToolUseID), opts...))
	}
}

// searchLocations are the directories a Grep or Glob searches: its path, or
// the working directory when it names none, and for a Glob whose pattern is
// absolute or climbs out of that directory, the pattern's directory before
// its first wildcard. A client that decides on locations sees every place
// the search reaches without parsing the tool's input.
func searchLocations(tool, path, pattern, cwd string) []acp.ToolCallLocation {
	base := cwd
	if path != "" {
		base = absPath(path, cwd)
	}
	locs := []acp.ToolCallLocation{{Path: base}}
	if tool != "Glob" || pattern == "" {
		return locs
	}
	dir := pattern
	if i := strings.IndexAny(dir, "*?[{"); i >= 0 {
		dir = filepath.Dir(dir[:i] + "x")
	}
	if rel := filepath.ToSlash(filepath.Clean(dir)); !filepath.IsAbs(dir) && rel != ".." && !strings.HasPrefix(rel, "../") {
		return locs
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(base, dir)
	}
	if dir = filepath.Clean(dir); dir != base {
		locs = append(locs, acp.ToolCallLocation{Path: dir})
	}
	return locs
}

// describeClaudeTool maps a Claude Code tool call to ACP: its kind, which the
// client's permission policy decides on, the files it acts on, and a title.
// An MCP tool is titled "server: tool".
func describeClaudeTool(tool string, input json.RawMessage, cwd string) toolInfo {
	if server, name, ok := cutMCP(tool); ok {
		return toolInfo{title: mcpTitle(server, name), kind: acp.ToolKindOther}
	}
	var in struct {
		Command      string `json:"command"`
		Description  string `json:"description"`
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		Path         string `json:"path"`
		Pattern      string `json:"pattern"`
		URL          string `json:"url"`
		Query        string `json:"query"`
		Skill        string `json:"skill"`
	}
	_ = json.Unmarshal(input, &in)
	loc := func(p string) []acp.ToolCallLocation {
		if p == "" {
			return nil
		}
		return []acp.ToolCallLocation{{Path: absPath(p, cwd)}}
	}
	withArg := func(verb, arg string) string {
		if arg == "" {
			return verb
		}
		return verb + " " + arg
	}
	switch tool {
	case "Bash", "PowerShell":
		title := in.Command
		if title == "" {
			title = in.Description
		}
		if title == "" {
			title = tool
		}
		return toolInfo{title: firstLine(title), kind: acp.ToolKindExecute}
	case "Read":
		return toolInfo{title: withArg("Read", in.FilePath), kind: acp.ToolKindRead, locations: loc(in.FilePath)}
	case "Edit", "MultiEdit":
		return toolInfo{title: withArg("Edit", in.FilePath), kind: acp.ToolKindEdit, locations: loc(in.FilePath)}
	case "Write":
		return toolInfo{title: withArg("Write", in.FilePath), kind: acp.ToolKindEdit, locations: loc(in.FilePath)}
	case "NotebookEdit":
		return toolInfo{title: withArg("Edit", in.NotebookPath), kind: acp.ToolKindEdit, locations: loc(in.NotebookPath)}
	case "Grep", "Glob":
		return toolInfo{title: withArg(tool, in.Pattern), kind: acp.ToolKindSearch, locations: searchLocations(tool, in.Path, in.Pattern, cwd)}
	case "WebFetch":
		return toolInfo{title: withArg("Fetch", in.URL), kind: acp.ToolKindFetch}
	case "WebSearch":
		return toolInfo{title: withArg("Search", in.Query), kind: acp.ToolKindFetch}
	case "Skill":
		return toolInfo{title: withArg("Skill", in.Skill), kind: acp.ToolKindOther}
	case "TodoWrite", "TaskCreate", "TaskUpdate", "TaskList":
		return toolInfo{title: tool, kind: acp.ToolKindThink}
	}
	return toolInfo{title: tool, kind: acp.ToolKindOther}
}
