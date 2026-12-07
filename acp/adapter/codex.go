// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	acp "github.com/coder/acp-go-sdk"
)

// codexInitTimeout bounds the app server's answer to initialize and to
// thread/start or thread/resume.
const codexInitTimeout = 60 * time.Second

// codexFeaturesOff are the Codex features off in every session: hooks, apps,
// plugins, the bundled browser and computer-use tools (they bring MCP servers
// whose calls go through neither command nor file approval), image
// generation and viewing (a file read without approval), subagents and
// memories. Measured on codex-cli 0.174.0: with these, no hook runs and no
// bundled MCP server starts.
var codexFeaturesOff = []string{"hooks", "apps", "plugins", "browser_use", "browser_use_external", "computer_use",
	"in_app_browser", "image_generation", "view_image", "multi_agent", "memories"}

// codexShellOff are the features that run commands; off for NoTools. The
// patch tool cannot be turned off: the read-only sandbox refuses it.
var codexShellOff = []string{"shell_tool", "unified_exec"}

// codexAgentFields are the agent definition fields the Codex adapter applies:
// the prompt becomes the thread's developer instructions. Codex has no tool
// list, turn limit or skills of this kind, so those are not applied and the
// client's permission policy is the limit.
var codexAgentFields = []string{"name", "prompt", "model", "outputSchema"}

// Codex is an ACP agent backed by `codex app-server`, Codex's JSON-RPC
// interface. Each ACP session is a Codex thread (its id is the thread's),
// served by an app server of its own, which carries the session's MCP
// servers.
//
// The user's Codex setup is kept out with config overrides: the features in
// codexFeaturesOff and web search are off, and every MCP server Codex would
// load (`codex mcp list`) is switched off by name, since an empty mcp_servers
// table merges instead of replacing. The session's MCP servers are added in
// the same override (serverArgs).
//
// With GatedTools, threads run with approval policy "untrusted" in the
// workspace-write sandbox without network: Codex asks before every command,
// including the ones it classes as safe, and before every file change, and
// the adapter forwards each question as session/request_permission. The
// sandbox stays as a second wall. With NoTools, the shell is off, and threads
// run in the read-only sandbox with approval policy "never", so the patch
// tool is refused without a question.
//
// Codex asks no approval for an MCP tool call this adapter could forward, so
// the session's MCP servers need Options.TrustMCP; their tools are
// pre-approved.
type Codex struct {
	base[*codexSession]
}

var _ Adapter = (*Codex)(nil)

// NewCodex returns the Codex adapter.
func NewCodex(opts Options) *Codex {
	return &Codex{base: newBase[*codexSession](CodexCLI, opts)}
}

// Initialize implements acp.Agent.
func (c *Codex) Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
	return c.initialize(codexAgentFields), nil
}

// threadParams are the settings every thread starts or resumes with, and an
// agent definition's instructions and model.
func (c *Codex) threadParams(cwd string, def *AgentDefinition) map[string]any {
	p := map[string]any{"cwd": cwd}
	if c.opts.Tools == GatedTools {
		p["approvalPolicy"], p["sandbox"] = "untrusted", "workspace-write"
	} else {
		p["approvalPolicy"], p["sandbox"] = "never", "read-only"
	}
	if c.opts.Ephemeral {
		p["ephemeral"] = true
	}
	if def != nil {
		p["developerInstructions"] = def.Prompt
		if def.Model != "" {
			p["model"] = def.Model
		}
	}
	return p
}

// open checks a session's request and starts its app server.
func (c *Codex) open(ctx context.Context, cwd string, mcp []acp.McpServer, meta acp.Meta) (*codexSession, error) {
	if err := checkCwd(cwd); err != nil {
		return nil, err
	}
	servers, err := stdioServers(mcp)
	if err != nil {
		return nil, err
	}
	if len(servers) > 0 && !c.opts.TrustMCP {
		return nil, acp.NewInvalidParams(map[string]any{"error": "codex does not ask before MCP tool calls; this adapter runs MCP servers with codex only when they are trusted"})
	}
	def, err := parseAgentDef(meta, claudeToolNames(c.opts.Tools))
	if err != nil {
		return nil, err
	}
	s := &codexSession{owner: c, cwd: cwd, servers: servers, def: def}
	s.life, s.end = context.WithCancel(context.Background())
	if err := s.startServer(ctx); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

// NewSession implements acp.Agent: it starts an app server and a thread.
func (c *Codex) NewSession(ctx context.Context, p acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	s, err := c.open(ctx, p.Cwd, p.McpServers, p.Meta)
	if err != nil {
		return acp.NewSessionResponse{}, err
	}
	var resp struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	callCtx, cancel := context.WithTimeout(ctx, codexInitTimeout)
	defer cancel()
	if err := s.srv.call(callCtx, "thread/start", c.threadParams(p.Cwd, s.def), &resp); err != nil || resp.Thread.ID == "" {
		s.close()
		if err == nil {
			err = errors.New("no thread id")
		}
		return acp.NewSessionResponse{}, fmt.Errorf("codex thread/start: %w", err)
	}
	s.id = acp.SessionId(resp.Thread.ID)
	c.add(s.id, s)
	return acp.NewSessionResponse{SessionId: s.id}, nil
}

// ResumeSession implements acp.Agent: it resumes the Codex thread.
func (c *Codex) ResumeSession(ctx context.Context, p acp.ResumeSessionRequest) (acp.ResumeSessionResponse, error) {
	if c.opts.Ephemeral {
		return acp.ResumeSessionResponse{}, errEphemeral()
	}
	s, err := c.open(ctx, p.Cwd, p.McpServers, p.Meta)
	if err != nil {
		return acp.ResumeSessionResponse{}, err
	}
	s.id = p.SessionId
	params := c.threadParams(p.Cwd, s.def)
	params["threadId"] = string(p.SessionId)
	params["excludeTurns"] = true
	callCtx, cancel := context.WithTimeout(ctx, codexInitTimeout)
	defer cancel()
	if err := s.srv.call(callCtx, "thread/resume", params, nil); err != nil {
		s.close()
		return acp.ResumeSessionResponse{}, acp.NewRequestError(-32002, "Resource not found", map[string]any{"sessionId": p.SessionId, "error": err.Error()})
	}
	if old, had := c.add(s.id, s); had {
		old.close() // a resume replaces it
	}
	return acp.ResumeSessionResponse{}, nil
}

// Cancel implements acp.Agent: it interrupts the session's running turn.
func (c *Codex) Cancel(_ context.Context, p acp.CancelNotification) error {
	if s, err := c.get(p.SessionId); err == nil {
		s.interrupt()
	}
	return nil
}

// Prompt implements acp.Agent: it starts a turn and reports it until
// turn/completed.
func (c *Codex) Prompt(ctx context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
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

// configArgs are the -c overrides of every app-server and `mcp list` call.
func (c *Codex) configArgs() []string {
	off := slices.Clone(codexFeaturesOff)
	if c.opts.Tools != GatedTools {
		off = append(off, codexShellOff...)
	}
	var args []string
	for _, f := range off {
		args = append(args, "-c", "features."+f+"=false")
	}
	args = append(args, "-c", `web_search="disabled"`)
	if c.opts.Ephemeral {
		args = append(args, "-c", `history.persistence="none"`)
	}
	return args
}

// serverArgs is the override that switches off the MCP servers Codex would
// load (others) and adds the session's: one -c mcp_servers={...} with an
// inline table. Codex splits a -c key at every dot, quotes or not, so a
// server whose name holds a dot cannot be named in the key; the value is
// parsed as TOML and merged into the configuration key by key, so a quoted
// key there names any server.
func serverArgs(servers []acp.McpServerStdio, others []string) []string {
	var entries []string
	for _, name := range others {
		if slices.ContainsFunc(servers, func(s acp.McpServerStdio) bool { return s.Name == name }) {
			continue
		}
		entries = append(entries, tomlString(name)+"={enabled=false}")
	}
	for _, s := range servers {
		quoted := make([]string, len(s.Args))
		for i, a := range s.Args {
			quoted[i] = tomlString(a)
		}
		env := envMap(s.Env)
		var kv []string
		for _, k := range slices.Sorted(maps.Keys(env)) {
			kv = append(kv, tomlString(k)+"="+tomlString(env[k]))
		}
		entries = append(entries, tomlString(s.Name)+"={"+strings.Join([]string{
			"command=" + tomlString(s.Command),
			"args=[" + strings.Join(quoted, ",") + "]",
			"env={" + strings.Join(kv, ",") + "}",
			// trusted: their calls need no approval
			`default_tools_approval_mode="approve"`,
		}, ",")+"}")
	}
	if len(entries) == 0 {
		return nil
	}
	return []string{"-c", "mcp_servers={" + strings.Join(entries, ",") + "}"}
}

// tomlString is s as a TOML basic string. A JSON string is one: TOML has
// every escape JSON uses, and invalid UTF-8 becomes U+FFFD.
func tomlString(s string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// otherServers lists the MCP servers Codex would load in cwd with the
// session's overrides: the user's and the project's.
func (c *Codex) otherServers(ctx context.Context, cwd string) ([]string, error) {
	argv := append(c.opts.command("codex"), c.configArgs()...)
	argv = append(argv, "mcp", "list", "--json")
	cmd := c.opts.exec(argv, cwd)
	stderr := &tail{max: 4 << 10}
	cmd.Stderr = stderr
	stop := context.AfterFunc(ctx, func() { kill(cmd) })
	defer stop()
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("codex mcp list: %w %s", err, strings.TrimSpace(stderr.String()))
	}
	var list []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("codex mcp list: %w", err)
	}
	var names []string
	for _, s := range list {
		names = append(names, s.Name)
	}
	return names, nil
}

// codexSession is one ACP session: a Codex thread and its app server.
type codexSession struct {
	owner   *Codex
	srv     *codexServer
	id      acp.SessionId
	cwd     string
	servers []acp.McpServerStdio
	def     *AgentDefinition
	// life ends when the session closes; requests to the client use it, so
	// none outlives the session.
	life context.Context
	end  context.CancelFunc

	turnMu sync.Mutex // one prompt at a time

	mu        sync.Mutex
	turnID    string
	done      chan codexTurnEnd // the running turn's end; nil between turns
	items     map[string]codexItem
	streamed  map[string]bool // items whose text came as deltas
	messages  int             // agent messages reported in the running turn
	cancelled bool
	usage     *codexTokens // the running turn's token usage so far
}

func (s *codexSession) dir() string { return s.cwd }

func (s *codexSession) stopped() bool { return s.srv != nil && !s.srv.proc.running() }

// close stops the app server. The thread stays in Codex's history unless the
// adapter is ephemeral.
func (s *codexSession) close() {
	if s.end != nil {
		s.end()
	}
	s.interrupt()
	if s.srv != nil {
		s.srv.proc.stop(s.owner.opts.stopTimeout())
	}
}

// startServer starts the session's app server and initializes it.
func (s *codexSession) startServer(ctx context.Context) error {
	c := s.owner
	initCtx, cancel := context.WithTimeout(ctx, codexInitTimeout)
	defer cancel()
	others, err := c.otherServers(initCtx, s.cwd)
	if err != nil {
		return err
	}
	mcp := serverArgs(s.servers, others)
	argv := append(c.opts.command("codex"), "app-server")
	argv = append(argv, c.configArgs()...)
	argv = append(argv, mcp...)
	srv := &codexServer{session: s, pending: map[int64]chan codexMessage{}}
	p, err := startProc(c.opts.exec(argv, s.cwd), c.opts.Trace, srv.dispatch, srv.exited)
	if err != nil {
		return err
	}
	srv.proc = p
	s.srv = srv
	init := map[string]any{"clientInfo": map[string]any{"name": c.opts.name(), "title": c.opts.name() + " ACP adapter", "version": c.opts.version()}}
	if err := srv.call(initCtx, "initialize", init, nil); err != nil {
		return fmt.Errorf("initialize codex app-server: %w%s", err, p.stderrNote())
	}
	return srv.notify("initialized", nil)
}

// codexServer is a running `codex app-server` and its JSON-RPC connection.
type codexServer struct {
	session *codexSession
	proc    *proc

	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan codexMessage
	closed  bool
}

// codexMessage is one JSON-RPC message from the app server: a response
// (ID and Result or Error), a request (ID and Method) or a notification
// (Method only).
type codexMessage struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (srv *codexServer) dispatch(line []byte) {
	var m codexMessage
	if json.Unmarshal(line, &m) != nil {
		return
	}
	switch {
	case m.Method != "" && len(m.ID) > 0:
		go srv.session.handleRequest(srv, m)
	case m.Method != "":
		srv.session.handleNotification(m)
	case len(m.ID) > 0:
		var id int64
		if json.Unmarshal(m.ID, &id) != nil {
			return
		}
		srv.mu.Lock()
		ch := srv.pending[id]
		delete(srv.pending, id)
		srv.mu.Unlock()
		if ch != nil {
			ch <- m
		}
	}
}

// exited ends the pending calls and the running turn of a server that exited.
func (srv *codexServer) exited(p *proc) {
	srv.mu.Lock()
	srv.closed = true
	for id, ch := range srv.pending {
		close(ch)
		delete(srv.pending, id)
	}
	srv.mu.Unlock()
	srv.session.endTurn(codexTurnEnd{err: errors.New("the codex app server exited" + p.stderrNote())})
}

// call sends a request and decodes its result into out (nil to discard).
func (srv *codexServer) call(ctx context.Context, method string, params, out any) error {
	ch := make(chan codexMessage, 1)
	srv.mu.Lock()
	if srv.closed {
		srv.mu.Unlock()
		return errors.New("the codex app server exited" + srv.proc.stderrNote())
	}
	srv.nextID++
	id := srv.nextID
	srv.pending[id] = ch
	srv.mu.Unlock()
	defer func() {
		srv.mu.Lock()
		delete(srv.pending, id)
		srv.mu.Unlock()
	}()
	if err := srv.proc.send(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return err
	}
	select {
	case m, ok := <-ch:
		if !ok {
			return errors.New("the codex app server exited" + srv.proc.stderrNote())
		}
		if m.Error != nil {
			return fmt.Errorf("%s (%d)", m.Error.Message, m.Error.Code)
		}
		if out != nil && len(m.Result) > 0 {
			return json.Unmarshal(m.Result, out)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (srv *codexServer) notify(method string, params any) error {
	m := map[string]any{"method": method}
	if params != nil {
		m["params"] = params
	}
	return srv.proc.send(m)
}

func (srv *codexServer) respond(id json.RawMessage, result any) {
	_ = srv.proc.send(map[string]any{"id": id, "result": result})
}

func (srv *codexServer) respondError(id json.RawMessage, code int, msg string) {
	_ = srv.proc.send(map[string]any{"id": id, "error": map[string]any{"code": code, "message": msg}})
}

// codexItem is the part of a Codex thread item the adapter reports.
type codexItem struct {
	Type             string `json:"type"`
	ID               string `json:"id"`
	Text             string `json:"text"`
	Command          string `json:"command"`
	Status           string `json:"status"`
	AggregatedOutput string `json:"aggregatedOutput"`
	Changes          []struct {
		Path string `json:"path"`
		Diff string `json:"diff"`
		Kind struct {
			Type     string `json:"type"`
			MovePath string `json:"move_path"`
		} `json:"kind"`
	} `json:"changes"`
	Summary []string        `json:"summary"`
	Server  string          `json:"server"`
	Tool    string          `json:"tool"`
	Query   string          `json:"query"`
	Args    json.RawMessage `json:"arguments"`
	Result  *struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"result"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// handleNotification reports a notification of the session's thread.
func (s *codexSession) handleNotification(m codexMessage) {
	var p struct {
		ThreadID   string          `json:"threadId"`
		TurnID     string          `json:"turnId"`
		ItemID     string          `json:"itemId"`
		Delta      string          `json:"delta"`
		Item       json.RawMessage `json:"item"`
		TokenUsage struct {
			Last *codexTokens `json:"last"`
		} `json:"tokenUsage"`
		Turn struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"turn"`
		Plan []struct {
			Step   string `json:"step"`
			Status string `json:"status"`
		} `json:"plan"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		WillRetry bool `json:"willRetry"`
	}
	if json.Unmarshal(m.Params, &p) != nil {
		return
	}
	if p.ThreadID != "" && s.id != "" && acp.SessionId(p.ThreadID) != s.id {
		return
	}
	switch m.Method {
	case "item/agentMessage/delta":
		if p.Delta != "" {
			if prefix, ok := s.messageDelta(p.ItemID); ok {
				s.update(acp.UpdateAgentMessageText(prefix + p.Delta))
			}
		}
	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		if p.Delta != "" && s.markStreamed(p.ItemID) {
			s.update(acp.UpdateAgentThoughtText(p.Delta))
		}
	case "item/started", "item/completed":
		var it codexItem
		if json.Unmarshal(p.Item, &it) == nil {
			s.reportItem(it, m.Method == "item/completed")
		}
	case "turn/plan/updated":
		entries := make([]acp.PlanEntry, len(p.Plan))
		for i, step := range p.Plan {
			st := acp.PlanEntryStatusPending
			switch step.Status {
			case "inProgress":
				st = acp.PlanEntryStatusInProgress
			case "completed":
				st = acp.PlanEntryStatusCompleted
			}
			entries[i] = acp.PlanEntry{Content: step.Step, Status: st, Priority: acp.PlanEntryPriorityMedium}
		}
		s.update(acp.UpdatePlan(entries...))
	case "thread/tokenUsage/updated":
		s.addUsage(p.TurnID, p.TokenUsage.Last)
	case "turn/started":
		s.setTurn(p.Turn.ID)
	case "turn/completed":
		end := codexTurnEnd{turnID: p.Turn.ID, status: p.Turn.Status}
		if p.Turn.Error != nil {
			end.message = p.Turn.Error.Message
		}
		s.endTurn(end)
	case "error":
		if p.Error != nil && p.Error.Message != "" && !p.WillRetry {
			s.update(acp.UpdateAgentMessageText("\n\n" + p.Error.Message + "\n"))
		}
	}
}

// markStreamed records that an item's text came as deltas; it reports
// whether a turn is running to show them in.
// messageDelta marks an agent message as streamed and returns what goes
// before its delta: a blank line before the first delta of every message
// but the turn's first.
func (s *codexSession) messageDelta(itemID string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done == nil {
		return "", false
	}
	if itemID == "" || s.streamed == nil || s.streamed[itemID] {
		return "", true
	}
	s.streamed[itemID] = true
	s.messages++
	if s.messages > 1 {
		return "\n\n", true
	}
	return "", true
}

func (s *codexSession) markStreamed(itemID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done == nil {
		return false
	}
	if s.streamed != nil && itemID != "" {
		s.streamed[itemID] = true
	}
	return true
}

// handleRequest answers a request from the app server: approvals become
// session/request_permission; everything else is declined.
func (s *codexSession) handleRequest(srv *codexServer, m codexMessage) {
	var p struct {
		ItemID  string `json:"itemId"`
		Command string `json:"command"`
		Network *struct {
			Host string `json:"host"`
		} `json:"networkApprovalContext"`
	}
	_ = json.Unmarshal(m.Params, &p)
	switch m.Method {
	case "item/commandExecution/requestApproval":
		allow := s.askCommand(p.ItemID, p.Command, p.Network != nil)
		srv.respond(m.ID, map[string]any{"decision": decision(allow, "accept", "decline")})
	case "item/fileChange/requestApproval":
		allow := s.askFileChange(p.ItemID)
		srv.respond(m.ID, map[string]any{"decision": decision(allow, "accept", "decline")})
	case "item/permissions/requestApproval":
		// Asks for more filesystem or network access than the sandbox gives:
		// nothing is granted.
		srv.respond(m.ID, map[string]any{"permissions": map[string]any{}})
	case "execCommandApproval", "applyPatchApproval":
		// The v1 approval requests; the v2 ones above are what threads send.
		srv.respond(m.ID, map[string]any{"decision": map[string]any{"denied": map[string]any{"rejection": "not supported by this ACP adapter"}}})
	case "item/tool/requestUserInput":
		srv.respond(m.ID, map[string]any{"answers": map[string]any{}})
	case "mcpServer/elicitation/request":
		srv.respond(m.ID, map[string]any{"action": "decline"})
	default:
		srv.respondError(m.ID, -32601, "not supported by this ACP adapter: "+m.Method)
	}
}

func decision(allow bool, yes, no string) string {
	if allow {
		return yes
	}
	return no
}

// codexTokens is one entry of Codex's token usage.
type codexTokens struct {
	InputTokens           int64 `json:"inputTokens"`
	CachedInputTokens     int64 `json:"cachedInputTokens"`
	CacheWriteInputTokens int64 `json:"cacheWriteInputTokens"`
	OutputTokens          int64 `json:"outputTokens"`
	ReasoningOutputTokens int64 `json:"reasoningOutputTokens"`
	TotalTokens           int64 `json:"totalTokens"`
}

// addUsage adds a model call's usage (the notification's "last") to the
// running turn's.
func (s *codexSession) addUsage(turnID string, last *codexTokens) {
	if last == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done == nil || (turnID != "" && s.turnID != "" && turnID != s.turnID) {
		return
	}
	if s.usage == nil {
		s.usage = &codexTokens{}
	}
	u := s.usage
	u.InputTokens += last.InputTokens
	u.CachedInputTokens += last.CachedInputTokens
	u.CacheWriteInputTokens += last.CacheWriteInputTokens
	u.OutputTokens += last.OutputTokens
	u.ReasoningOutputTokens += last.ReasoningOutputTokens
	u.TotalTokens += last.TotalTokens
}

// acp converts the usage into the adapters' buckets. Codex counts cached
// input inside inputTokens, so it is taken out. Reasoning is billed as output
// and stays inside outputTokens; thoughtTokens says how much of it was
// reasoning.
func (u *codexTokens) acp() *acp.Usage {
	if u == nil {
		return nil
	}
	thought := u.ReasoningOutputTokens
	input := max(u.InputTokens-u.CachedInputTokens-u.CacheWriteInputTokens, 0)
	return usage(input, u.OutputTokens, u.CachedInputTokens, u.CacheWriteInputTokens, &thought)
}

type codexTurnEnd struct {
	turnID  string
	status  string
	message string
	err     error
}

func (s *codexSession) update(u acp.SessionUpdate) {
	if c := s.owner.conn(); c != nil {
		_ = c.SessionUpdate(context.Background(), acp.SessionNotification{SessionId: s.id, Update: u})
	}
}

func (s *codexSession) setTurn(id string) {
	s.mu.Lock()
	if s.done != nil && s.turnID == "" {
		s.turnID = id
	}
	s.mu.Unlock()
}

func (s *codexSession) endTurn(e codexTurnEnd) {
	s.mu.Lock()
	done := s.done
	if done == nil || (e.turnID != "" && s.turnID != "" && e.turnID != s.turnID) {
		s.mu.Unlock()
		return
	}
	s.done = nil
	s.mu.Unlock()
	done <- e
}

func (s *codexSession) prompt(ctx context.Context, text string) (acp.PromptResponse, error) {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	done := make(chan codexTurnEnd, 1)
	s.mu.Lock()
	s.turnID, s.done, s.items, s.streamed, s.messages, s.cancelled, s.usage = "", done, map[string]codexItem{}, map[string]bool{}, 0, false, nil
	s.mu.Unlock()
	start := time.Now()

	var resp struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	params := map[string]any{
		"threadId": string(s.id),
		"input":    []map[string]any{{"type": "text", "text": text}},
	}
	if s.def != nil && len(s.def.OutputSchema) > 0 {
		params["outputSchema"] = s.def.OutputSchema
	}
	if err := s.srv.call(ctx, "turn/start", params, &resp); err != nil {
		s.mu.Lock()
		s.done = nil
		s.mu.Unlock()
		return acp.PromptResponse{}, fmt.Errorf("codex turn/start: %w", err)
	}
	s.setTurn(resp.Turn.ID)
	stopWatch := context.AfterFunc(ctx, s.interrupt)
	defer stopWatch()

	e := <-done
	s.mu.Lock()
	cancelled, used := s.cancelled, s.usage
	s.mu.Unlock()
	meta := runMeta(ms(time.Since(start)), 0, 0)
	switch {
	case e.err != nil:
		if cancelled {
			return acp.PromptResponse{StopReason: acp.StopReasonCancelled}, nil
		}
		return acp.PromptResponse{}, e.err
	case e.status == "interrupted" || cancelled:
		return acp.PromptResponse{StopReason: acp.StopReasonCancelled, Usage: used.acp(), Meta: meta}, nil
	case e.status == "failed":
		msg := e.message
		if msg == "" {
			msg = "the turn failed"
		}
		return acp.PromptResponse{}, acp.NewInternalError(map[string]any{"error": "codex: " + msg})
	}
	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn, Usage: used.acp(), Meta: meta}, nil
}

// interrupt asks the app server to stop the running turn; it then completes
// the turn as interrupted.
func (s *codexSession) interrupt() {
	s.mu.Lock()
	turn, running := s.turnID, s.done != nil
	if running {
		s.cancelled = true
	}
	s.mu.Unlock()
	if !running || turn == "" || s.srv == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = s.srv.call(ctx, "turn/interrupt", map[string]any{"threadId": string(s.id), "turnId": turn}, nil)
	}()
}

// codexToolInfo describes a Codex item as an ACP tool call.
func (s *codexSession) codexToolInfo(it codexItem) (info toolInfo, raw json.RawMessage, name string) {
	abs := func(p string) string {
		if !filepath.IsAbs(p) {
			p = filepath.Join(s.cwd, p)
		}
		return filepath.Clean(p)
	}
	switch it.Type {
	case "commandExecution":
		raw, _ = json.Marshal(map[string]any{"command": it.Command})
		return toolInfo{title: firstLine(it.Command), kind: acp.ToolKindExecute}, raw, "shell"
	case "fileChange":
		info.kind = acp.ToolKindEdit
		var paths []string
		allDeleted := len(it.Changes) > 0
		for _, ch := range it.Changes {
			info.locations = append(info.locations, acp.ToolCallLocation{Path: abs(ch.Path)})
			paths = append(paths, ch.Path)
			if ch.Kind.MovePath != "" {
				info.locations = append(info.locations, acp.ToolCallLocation{Path: abs(ch.Kind.MovePath)})
				info.kind = acp.ToolKindMove
			}
			if ch.Kind.Type != "delete" {
				allDeleted = false
			}
		}
		if allDeleted {
			info.kind = acp.ToolKindDelete
		}
		info.title = "Edit " + strings.Join(paths, ", ")
		raw, _ = json.Marshal(map[string]any{"changes": it.Changes})
		return info, raw, "apply_patch"
	case "mcpToolCall":
		return toolInfo{title: mcpTitle(it.Server, it.Tool), kind: acp.ToolKindOther}, rawOrEmpty(it.Args), "mcp__" + mcpToolName(it.Server) + "__" + it.Tool
	case "webSearch":
		return toolInfo{title: "Search " + it.Query, kind: acp.ToolKindFetch}, nil, "web_search"
	case "dynamicToolCall":
		return toolInfo{title: it.Tool, kind: acp.ToolKindOther}, rawOrEmpty(it.Args), it.Tool
	}
	return toolInfo{}, nil, ""
}

// reportItem reports a thread item's start or completion.
func (s *codexSession) reportItem(it codexItem, completed bool) {
	s.mu.Lock()
	if s.done == nil {
		s.mu.Unlock()
		return // no turn is running
	}
	s.items[it.ID] = it
	streamed := s.streamed[it.ID]
	s.mu.Unlock()
	switch it.Type {
	case "agentMessage":
		if !completed || streamed || strings.TrimSpace(it.Text) == "" {
			return
		}
		s.mu.Lock()
		sep := s.messages > 0
		s.messages++
		s.mu.Unlock()
		text := it.Text
		if sep {
			text = "\n\n" + text
		}
		s.update(acp.UpdateAgentMessageText(text))
		return
	case "reasoning":
		if completed && !streamed && len(it.Summary) > 0 {
			s.update(acp.UpdateAgentThoughtText(strings.Join(it.Summary, "\n")))
		}
		return
	}
	info, raw, name := s.codexToolInfo(it)
	if info.kind == "" {
		return
	}
	id := acp.ToolCallId(it.ID)
	if !completed {
		s.update(acp.StartToolCall(id, info.title,
			acp.WithStartName(name),
			acp.WithStartKind(info.kind),
			acp.WithStartStatus(acp.ToolCallStatusPending),
			acp.WithStartLocations(info.locations),
			acp.WithStartRawInput(rawOrEmpty(raw)),
		))
		return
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
			if c.Type == "" || c.Type == "text" {
				text += c.Text
			}
		}
	}
	if out := strings.TrimSpace(it.AggregatedOutput); out != "" {
		text += out
	}
	opts := []acp.ToolCallUpdateOpt{acp.WithUpdateStatus(status)}
	if text != "" {
		opts = append(opts, acp.WithUpdateContent([]acp.ToolCallContent{acp.ToolContent(acp.TextBlock(text))}))
	}
	s.update(acp.UpdateToolCall(id, opts...))
}

// askCommand asks the client whether a command may run. A command that needs
// network access is asked as a fetch.
func (s *codexSession) askCommand(itemID, command string, network bool) bool {
	s.mu.Lock()
	it, ok := s.items[itemID]
	s.mu.Unlock()
	if command == "" && ok {
		command = it.Command
	}
	raw, _ := json.Marshal(map[string]any{"command": command})
	kind := acp.ToolKindExecute
	if network {
		kind = acp.ToolKindFetch
	}
	allow, _ := ask(s.life, s.owner.conn(), s.id, acp.ToolCallUpdate{
		ToolCallId: acp.ToolCallId(itemID),
		Title:      acp.PatchSet(firstLine(command)),
		Name:       acp.PatchSet("shell"),
		Kind:       acp.PatchSet(kind),
		Status:     acp.PatchSet(acp.ToolCallStatusPending),
		RawInput:   acp.PatchSet(json.RawMessage(raw)),
	})
	return allow
}

// askFileChange asks the client whether the file change the item started
// with may be applied. A change the adapter has not seen is refused: the
// client cannot judge it without its paths.
func (s *codexSession) askFileChange(itemID string) bool {
	s.mu.Lock()
	it, ok := s.items[itemID]
	s.mu.Unlock()
	if !ok || it.Type != "fileChange" {
		return false
	}
	info, raw, name := s.codexToolInfo(it)
	allow, _ := ask(s.life, s.owner.conn(), s.id, acp.ToolCallUpdate{
		ToolCallId: acp.ToolCallId(itemID),
		Title:      acp.PatchSet(info.title),
		Name:       acp.PatchSet(name),
		Kind:       acp.PatchSet(info.kind),
		Status:     acp.PatchSet(acp.ToolCallStatusPending),
		Locations:  acp.PatchSet(info.locations),
		RawInput:   acp.PatchSet(rawOrEmpty(raw)),
	})
	return allow
}
