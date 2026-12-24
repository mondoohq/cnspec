// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Masterminds/semver"
	acp "github.com/coder/acp-go-sdk"
)

// codexInitTimeout bounds the app server's answer to initialize and to
// thread/start or thread/resume.
const codexInitTimeout = 60 * time.Second

// codexFeaturesOff are the Codex features off in every session: hooks, apps,
// plugins, the bundled browser and computer-use tools (they bring MCP servers
// whose calls go through neither command nor file approval), image
// generation and viewing (a file read without approval), and memories.
// Measured on codex-cli 0.174.0: with these, no hook runs and no bundled MCP
// server starts. multi_agent and multi_agent_v2 are for sub-agents, which
// also need codexAgentsOff.
var codexFeaturesOff = []string{"hooks", "apps", "plugins", "browser_use", "browser_use_external", "computer_use",
	"in_app_browser", "image_generation", "view_image", "multi_agent", "multi_agent_v2", "memories"}

// codexAgentsOff turns sub-agents off for the models whose entry in Codex's
// model list asks for them, whatever the features say. A sub-agent is a
// thread of its own: the adapter does not report its tool calls, and it goes
// on when the client cancels the session's turn. The features in
// codexFeaturesOff are needed as well: multi_agent_v2=true in the user's
// configuration wins over this setting. Measured on codex-cli 0.174.0 with
// every model of its list and with models it does not know.
//
// Codex before 0.145 takes "enabled" for the name of an agent role and does
// not start (codexOldAgents is in its error). It gets the features only, which
// is enough for all models but a few of 0.144's.
var codexAgentsOff = []string{"-c", "agents.enabled=false"}

const codexOldAgents = "AgentRoleToml"

// codexShellOff are the features that run commands; off for NoTools. The
// patch tool cannot be turned off: the read-only sandbox refuses it.
var codexShellOff = []string{"shell_tool", "unified_exec"}

// codexTerminalOff are the features off for GatedTools: commands that run in
// a terminal. Codex keeps such a command's input open, and what the model
// types into it (the write_stdin tool) is asked only for a command that runs
// outside the sandbox. Without a terminal a command's input is closed, and
// write_stdin can only wait for it or interrupt it. Measured on codex-cli
// 0.174.0, where unified_exec=false keeps both tools as they are. Codex before
// 0.154 ignores the setting, so GatedTools needs codexGatedMin.
var codexTerminalOff = []string{"unified_exec_tty"}

// codexGatedMin is the oldest Codex release that runs with GatedTools.
var codexGatedMin = semver.MustParse("0.154.0")

// codexUserAgent matches the start of the user agent that the app server
// answers initialize with: the client's name, then Codex's own version, as in
// "cnspec/0.174.0 (Ubuntu 24.4.0; x86_64) linux (cnspec; 14.1.0)".
var codexUserAgent = regexp.MustCompile(`^[^(]*/(\d+\.\d+\.\d+[^ /(]*) \(`)

// checkGatedVersion returns an error unless the app server's user agent names
// a Codex release that GatedTools can run with. A version that cannot be read
// is an error too.
func checkGatedVersion(userAgent string) error {
	m := codexUserAgent.FindStringSubmatch(userAgent)
	if m == nil {
		return fmt.Errorf("cannot read the codex version from %q; sessions with file and shell tools need codex %s or newer", userAgent, codexGatedMin)
	}
	v, err := semver.NewVersion(m[1])
	if err != nil {
		return fmt.Errorf("cannot read the codex version %q: %w", m[1], err)
	}
	if v.LessThan(codexGatedMin) {
		return fmt.Errorf("codex %s is too old: sessions with file and shell tools need codex %s or newer; update codex and try again", v, codexGatedMin)
	}
	return nil
}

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
// codexFeaturesOff and web search are off, the AGENTS.md files of the project
// are not read, and every MCP server Codex would
// load (`codex mcp list`) is switched off by name, since an empty mcp_servers
// table merges instead of replacing. The session's MCP servers are added in
// the same override (serverArgs).
//
// With GatedTools, threads run with approval policy "untrusted" in the
// workspace-write sandbox without network: Codex asks before every command,
// including the ones it classes as safe, and before every file change, and
// the adapter forwards each question as session/request_permission. Commands
// get no terminal, so that none takes input nobody was asked about
// (codexTerminalOff); a Codex too old for that is refused (codexGatedMin).
// The sandbox stays as a second wall. With NoTools, the shell is off, and
// threads run in the read-only sandbox with approval policy "never", so the
// patch tool is refused without a question.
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
	if c.opts.Tools == GatedTools {
		off = append(off, codexTerminalOff...)
	} else {
		off = append(off, codexShellOff...)
	}
	var args []string
	for _, f := range off {
		args = append(args, "-c", "features."+f+"=false")
	}
	// Codex reads AGENTS.md from the project's root down to the session's
	// directory; 0 bytes turns that off.
	args = append(args, "-c", `web_search="disabled"`, "-c", "project_doc_max_bytes=0")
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
//
// The values of the servers' environments stay off the command line where
// they can: passEnv decides, and the override then only names the variable
// (env_vars), which Codex passes on from its own environment.
func serverArgs(servers []acp.McpServerStdio, others []string, pass map[string]string) []string {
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
		var kv, vars []string
		for _, k := range slices.Sorted(maps.Keys(env)) {
			if v, ok := pass[k]; ok && v == env[k] {
				vars = append(vars, tomlString(k))
				continue
			}
			kv = append(kv, tomlString(k)+"="+tomlString(env[k]))
		}
		fields := []string{
			"command=" + tomlString(s.Command),
			"args=[" + strings.Join(quoted, ",") + "]",
			"env={" + strings.Join(kv, ",") + "}",
			// trusted: their calls need no approval
			`default_tools_approval_mode="approve"`,
		}
		if len(vars) > 0 {
			fields = append(fields, "env_vars=["+strings.Join(vars, ",")+"]")
		}
		entries = append(entries, tomlString(s.Name)+"={"+strings.Join(fields, ",")+"}")
	}
	if len(entries) == 0 {
		return nil
	}
	return []string{"-c", "mcp_servers={" + strings.Join(entries, ",") + "}"}
}

// codexReads are prefixes of the variables Codex, its launcher or the dynamic
// linker read: set for an MCP server, they must not reach Codex itself.
var codexReads = []string{"CODEX_", "OPENAI_BASE", "OPENAI_ORG", "OPENAI_PROJECT", "RUST_", "NODE_", "SSL_", "LD_", "DYLD_",
	"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"}

// passEnv are the variables of the servers' environments that Codex can get in
// its own environment, environ, and pass on. A variable stays out when Codex
// would act on it, when environ has another value for it, or when two servers
// disagree about it: those keep their value in the override.
func passEnv(servers []acp.McpServerStdio, environ []string) map[string]string {
	current := map[string]string{}
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		current[strings.ToUpper(k)] = v
	}
	// Names are compared without case, as Windows does. seen has each name's
	// value, and differ the names with more than one.
	pass, seen, differ := map[string]string{}, map[string]string{}, map[string]bool{}
	for _, s := range servers {
		for k, v := range envMap(s.Env) {
			up := strings.ToUpper(k)
			if have, ok := current[up]; ok && have != v {
				differ[up] = true
			}
			if have, ok := seen[up]; ok && have != v {
				differ[up] = true
			}
			if slices.ContainsFunc(codexReads, func(p string) bool { return strings.HasPrefix(up, p) }) {
				differ[up] = true
			}
			seen[up], pass[k] = v, v
		}
	}
	maps.DeleteFunc(pass, func(k, _ string) bool { return differ[strings.ToUpper(k)] })
	return pass
}

// setPassEnv adds pass to the environment of Codex. With GatedTools it also
// blanks the ones it adds for the commands Codex runs, which would otherwise
// inherit them. A variable that Codex has anyway, such as a PATH that a server
// repeats, stays as it is.
func (c *Codex) setPassEnv(cmd *exec.Cmd, pass map[string]string) {
	if len(pass) == 0 {
		return
	}
	cmd.Env = cmd.Environ()
	has := map[string]bool{}
	for _, kv := range cmd.Env {
		k, _, _ := strings.Cut(kv, "=")
		has[strings.ToUpper(k)] = true
	}
	var blank []string
	for _, k := range slices.Sorted(maps.Keys(pass)) {
		if has[strings.ToUpper(k)] {
			continue // passEnv takes it only with the same value
		}
		cmd.Env = append(cmd.Env, k+"="+pass[k])
		blank = append(blank, tomlString(k)+`=""`)
	}
	if c.opts.Tools == GatedTools && len(blank) > 0 {
		cmd.Args = append(cmd.Args, "-c", "shell_environment_policy={set={"+strings.Join(blank, ",")+"}}")
	}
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
// session's overrides, config: the user's and the project's.
func (c *Codex) otherServers(ctx context.Context, cwd string, config []string) ([]string, error) {
	argv := append(c.opts.command("codex"), config...)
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
	config := append(c.configArgs(), codexAgentsOff...)
	others, err := c.otherServers(initCtx, s.cwd, config)
	if err != nil && strings.Contains(err.Error(), codexOldAgents) {
		config = c.configArgs()
		others, err = c.otherServers(initCtx, s.cwd, config)
	}
	if err != nil {
		return err
	}
	argv := append(c.opts.command("codex"), "app-server")
	argv = append(argv, config...)
	cmd := c.opts.exec(argv, s.cwd)
	pass := passEnv(s.servers, cmd.Environ())
	cmd.Args = append(cmd.Args, serverArgs(s.servers, others, pass)...)
	c.setPassEnv(cmd, pass)
	srv := &codexServer{session: s, pending: map[int64]chan codexMessage{}}
	p, err := startProc(cmd, c.opts.Trace, srv.dispatch, srv.exited)
	if err != nil {
		return err
	}
	srv.proc = p
	s.srv = srv
	init := map[string]any{"clientInfo": map[string]any{"name": c.opts.name(), "title": c.opts.name() + " ACP adapter", "version": c.opts.version()}}
	var resp struct {
		UserAgent string `json:"userAgent"`
	}
	if err := srv.call(initCtx, "initialize", init, &resp); err != nil {
		return fmt.Errorf("initialize codex app-server: %w%s", err, p.stderrNote())
	}
	if c.opts.Tools == GatedTools {
		if err := checkGatedVersion(resp.UserAgent); err != nil {
			return err
		}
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
				s.update(messageText(p.ItemID, prefix+p.Delta))
			}
		}
	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		if p.Delta != "" && s.markStreamed(p.ItemID) {
			s.update(thoughtText(p.ItemID, p.Delta))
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
			s.update(messageText("error-"+p.TurnID, "\n\n"+p.Error.Message+"\n"))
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
	var p codexApproval
	_ = json.Unmarshal(m.Params, &p)
	switch m.Method {
	case "item/commandExecution/requestApproval":
		allow := s.askCommand(p)
		srv.respond(m.ID, map[string]any{"decision": decision(allow, "accept", "decline")})
	case "item/fileChange/requestApproval":
		allow := s.askFileChange(p)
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

// codexApproval is a command or file change approval request: the call, and
// what an approval covers.
type codexApproval struct {
	ItemID  string `json:"itemId"`
	Kind    string `json:"kind"` // command (also when empty) or writeStdin
	Command string `json:"command"`
	Cwd     string `json:"cwd"`
	Reason  string `json:"reason"` // why the call needs more than the sandbox gives
	// Network is the connection an approval allows.
	Network *struct {
		Host     string `json:"host"`
		Protocol string `json:"protocol"`
	} `json:"networkApprovalContext"`
	// GrantRoot is a directory an approved file change may write under from
	// then on.
	GrantRoot string `json:"grantRoot"`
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
		s.update(messageText(it.ID, text))
		return
	case "reasoning":
		if completed && !streamed && len(it.Summary) > 0 {
			s.update(thoughtText(it.ID, strings.Join(it.Summary, "\n")))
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
// network access is asked as a fetch from its host. A request that names
// neither a command nor a host, or is of a kind the adapter does not know, is
// refused: the client could not tell what it allows.
func (s *codexSession) askCommand(p codexApproval) bool {
	itemID, command := p.ItemID, p.Command
	s.mu.Lock()
	it, ok := s.items[itemID]
	s.mu.Unlock()
	if command == "" && ok {
		command = it.Command
	}
	title := firstLine(command)
	input := map[string]any{"command": command}
	if p.Cwd != "" {
		input["cwd"] = p.Cwd
	}
	if p.Reason != "" {
		input["reason"] = p.Reason
	}
	switch p.Kind {
	case "", "command":
	case "writeStdin":
		title = "Type into: " + title
		input["kind"] = p.Kind
	default:
		return false
	}
	kind := acp.ToolKindExecute
	if p.Network != nil {
		if p.Network.Host == "" {
			return false
		}
		kind = acp.ToolKindFetch
		input["network"] = p.Network
		title = strings.TrimSuffix("Connect to "+p.Network.Host+": "+title, ": ")
	} else if command == "" {
		return false
	}
	raw, _ := json.Marshal(input)
	allow, _ := ask(s.life, s.owner.conn(), s.id, acp.ToolCallUpdate{
		ToolCallId: acp.ToolCallId(itemID),
		Title:      acp.PatchSet(title),
		Name:       acp.PatchSet("shell"),
		Kind:       acp.PatchSet(kind),
		Status:     acp.PatchSet(acp.ToolCallStatusPending),
		RawInput:   acp.PatchSet(json.RawMessage(raw)),
	})
	return allow
}

// askFileChange asks the client whether the file change the item started
// with may be applied. A change the adapter has not seen is refused: the
// client cannot judge it without its paths. A directory the approval opens for
// later changes is one of the request's locations.
func (s *codexSession) askFileChange(p codexApproval) bool {
	itemID := p.ItemID
	s.mu.Lock()
	it, ok := s.items[itemID]
	s.mu.Unlock()
	if !ok || it.Type != "fileChange" {
		return false
	}
	info, raw, name := s.codexToolInfo(it)
	if p.GrantRoot != "" || p.Reason != "" {
		input := map[string]any{"changes": it.Changes}
		if p.Reason != "" {
			input["reason"] = p.Reason
		}
		if p.GrantRoot != "" {
			root := absPath(p.GrantRoot, s.cwd)
			input["grantRoot"] = root
			info.title += ", and allow changes under " + root
			info.locations = append(info.locations, acp.ToolCallLocation{Path: root})
		}
		raw, _ = json.Marshal(input)
	}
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
