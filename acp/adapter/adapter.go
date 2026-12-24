// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package adapter presents coding agent CLIs that have no Agent Client
// Protocol mode of their own as ACP agents (https://agentclientprotocol.com):
// Claude Code (its two-way stream-json mode), Codex (`codex app-server`) and
// pi (`pi --mode rpc`). Each adapter implements acp.Agent and translates the
// protocol to its CLI, one CLI process per session.
//
// An adapter is used in one of two ways:
//
//   - in-process: give it a Client with SetClient and call its acp.Agent
//     methods directly;
//   - served on stdio (or any pair of streams): Serve runs it as an ACP agent
//     until the client hangs up.
//
// The adapters speak ACP v1 and use only what v2 keeps: no client file system
// or terminal, no session/load, no session modes. Each tool call is reported
// from its first update under a stable toolCallId. A CLI that streams a tool
// call announces it before its input is complete, so the first update may
// hold only the tool's name and kind; its title, locations and input follow
// in a tool_call_update. A session/request_permission always describes the
// call in full, so a client can judge it on the request alone.
//
// # Restriction
//
// Every session runs with the user's own CLI configuration kept out as far as
// each CLI allows: no user or project settings, hooks, plugins, extensions or
// skills, and none of the user's MCP servers. What the session may do is set
// by two options:
//
//   - Options.Tools says which of the CLI's built-in tools are on: none
//     (NoTools, the default) or the file, search and shell tools (GatedTools).
//     Every call of a built-in tool that is on is asked of the client with
//     session/request_permission before it runs; a refusal tells the model
//     why, and the tool does not run.
//   - The MCP servers the client passes in session/new are the only MCP
//     servers the CLI loads. Their tool calls are asked of the client too,
//     unless Options.TrustMCP says the client gates them itself.
//
// # Extension
//
// A client may send an agent definition in session/new's _meta (MetaAgent): a
// name, a prompt, a narrower tool list, a model, a turn limit, an output
// schema and skills. It only narrows what the session may do. A client may
// give the reason for a refusal in its session/request_permission answer
// (MetaReason), and gets a turn's timings in session/prompt's answer
// (MetaRun).
//
// # Usage
//
// session/prompt's answer reports token usage in buckets that do not overlap,
// so each is billed at its own rate: InputTokens is the uncached input,
// CachedReadTokens and CachedWriteTokens are the cache reads and writes,
// OutputTokens is the output including reasoning, ThoughtTokens says how much
// of the output was reasoning, and TotalTokens is the sum of input, cache
// reads, cache writes and output.
package adapter

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"go.mondoo.com/cnspec/acp/acpconn"
)

// Tools says which of a CLI's built-in tools a session gets.
type Tools int

const (
	// NoTools turns every built-in tool of the CLI off (files, search, shell,
	// web): the session acts only through the MCP servers the client passes
	// in session/new.
	NoTools Tools = iota
	// GatedTools turns on the CLI's file, search and shell tools. Each call
	// is asked of the client with session/request_permission before it runs.
	// Codex must be 0.154.0 or newer.
	GatedTools
)

// Options configure an adapter. The zero value is usable: the CLI on PATH,
// no built-in tools, every MCP tool call asked of the client, sessions saved
// by the CLI so they can be resumed.
type Options struct {
	// Command is the CLI's program and leading arguments; empty means the
	// CLI's usual name on PATH ("claude", "codex", "pi").
	Command []string
	// Env is added to the adapter's environment for the CLI; nil leaves the
	// CLI the adapter's environment as it is.
	Env []string
	// Tools says which built-in tools a session gets.
	Tools Tools
	// TrustMCP runs the tools of the MCP servers a client passes in
	// session/new without asking it: the client serves them, and gates them
	// itself. Otherwise each of their calls is asked like a built-in tool's.
	TrustMCP bool
	// ReplaceSystemPrompt puts an agent definition's prompt in place of the
	// CLI's own system prompt where the CLI allows that (pi); otherwise it is
	// added to it.
	ReplaceSystemPrompt bool
	// Ephemeral keeps the CLI from saving its sessions: they cannot be
	// resumed, and the adapter does not offer session/resume.
	Ephemeral bool
	// Name is the implementation name the adapter reports: "<Name>-<cli>" in
	// initialize, and the prefix of the temporary directories it creates.
	// Empty means "mondoo-acp".
	Name string
	// Version is the implementation version the adapter reports; empty
	// means "dev".
	Version string
	// TempDir is where sessions' temporary directories are created (the
	// configuration files the adapter generates for the CLI, 0600 in a 0700
	// directory, removed when the session closes); empty means os.TempDir().
	TempDir string
	// StopTimeout is how long a CLI may take to exit once its input closed
	// before it is killed; zero means 3 seconds.
	StopTimeout time.Duration
	// Trace, when set, receives every line the CLIs write on stdout, as
	// written. It is meant for recording transcripts in tests.
	Trace io.Writer
}

func (o Options) name() string {
	if o.Name != "" {
		return o.Name
	}
	return "mondoo-acp"
}

func (o Options) version() string {
	if o.Version != "" {
		return o.Version
	}
	return "dev"
}

func (o Options) stopTimeout() time.Duration {
	if o.StopTimeout > 0 {
		return o.StopTimeout
	}
	return 3 * time.Second
}

func (o Options) command(def string) []string {
	if len(o.Command) > 0 {
		return slices.Clone(o.Command)
	}
	return []string{def}
}

// tempDir creates a session's temporary directory.
func (o Options) tempDir(cli string) (string, error) {
	return os.MkdirTemp(o.TempDir, o.name()+"-"+cli+"-")
}

// exec builds the command that runs a CLI in dir, in a process group of its
// own, with the adapter's environment.
func (o Options) exec(argv []string, dir string) *exec.Cmd {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	if o.Env != nil {
		cmd.Env = append(os.Environ(), o.Env...)
	}
	// a child the CLI started may hold its output open after it is killed;
	// stop waiting for it
	cmd.WaitDelay = 2 * time.Second
	ownGroup(cmd)
	return cmd
}

// messageText is an agent message chunk of the message id. Every chunk of one
// message carries its id, and the next message a new one, so a client can
// tell where one message ends: the text before a tool call from the answer
// after it. An empty id sends the chunk without one.
func messageText(id, text string) acp.SessionUpdate {
	u := acp.UpdateAgentMessageText(text)
	if id != "" {
		mid := acp.MessageId(id)
		u.AgentMessageChunk.MessageId = &mid
	}
	return u
}

// thoughtText is an agent thought chunk of the message id.
func thoughtText(id, text string) acp.SessionUpdate {
	u := acp.UpdateAgentThoughtText(text)
	if id != "" {
		mid := acp.MessageId(id)
		u.AgentThoughtChunk.MessageId = &mid
	}
	return u
}

// Client is what an adapter sends to the ACP client: session updates and
// permission requests. *acp.AgentSideConnection is one.
type Client interface {
	SessionUpdate(ctx context.Context, n acp.SessionNotification) error
	RequestPermission(ctx context.Context, req acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error)
}

// Adapter is an ACP agent backed by a CLI.
type Adapter interface {
	acp.Agent
	// SetClient gives the adapter the client it reports updates and asks
	// permissions of. Serve calls it; an in-process user calls it before
	// the first session.
	SetClient(Client)
	// Close stops every session's CLI and removes their temporary files.
	Close() error
	// Exited tells whether the adapter has sessions and the CLI of every
	// one of them was started and has exited.
	Exited() bool
}

// The CLIs New knows.
const (
	ClaudeCode = "claude"
	CodexCLI   = "codex"
	PiCLI      = "pi"
)

// New returns the adapter for a CLI: ClaudeCode, CodexCLI or PiCLI.
func New(cli string, opts Options) (Adapter, error) {
	switch cli {
	case ClaudeCode:
		return NewClaude(opts), nil
	case CodexCLI:
		return NewCodex(opts), nil
	case PiCLI:
		return NewPi(opts), nil
	}
	return nil, fmt.Errorf("no ACP adapter for %q", cli)
}

// Serve runs an adapter as an ACP agent on in (the client's requests) and out
// (the agent's messages) until the client closes the connection or ctx ends,
// then stops every CLI the adapter started.
func Serve(ctx context.Context, a Adapter, in io.Reader, out io.Writer) error {
	conn := acpconn.NewAgentSide(a, out, in)
	a.SetClient(conn)
	select {
	case <-conn.Done():
	case <-ctx.Done():
	}
	return a.Close()
}

// claudeToolNames are the tool names an agent definition may list, which
// every adapter takes in Claude Code's spelling.
func claudeToolNames(t Tools) []string {
	if t == GatedTools {
		return append(slices.Clone(claudeGatedTools), claudeSkill)
	}
	return []string{claudeSkill}
}

// session is what the adapters' session tables need of a session.
type session interface {
	close()
	dir() string
	// stopped tells whether the session's CLI was started and has exited.
	stopped() bool
}

// base is what every adapter shares: its options, its client and its
// sessions, in the order they were opened.
type base[S session] struct {
	opts   Options
	cli    string // "claude", "codex", "pi"
	client atomic.Pointer[clientBox]

	mu       sync.Mutex
	sessions map[acp.SessionId]S
	order    []acp.SessionId
}

type clientBox struct{ Client }

func newBase[S session](cli string, opts Options) base[S] {
	return base[S]{opts: opts, cli: cli, sessions: map[acp.SessionId]S{}}
}

// SetClient implements Adapter.
func (b *base[S]) SetClient(c Client) { b.client.Store(&clientBox{c}) }

func (b *base[S]) conn() Client {
	if c := b.client.Load(); c != nil {
		return c.Client
	}
	return nil
}

// initialize is the answer to initialize, with the agent definition fields
// the adapter applies.
func (b *base[S]) initialize(fields []string) acp.InitializeResponse {
	caps := acp.SessionCapabilities{
		Close: &acp.SessionCloseCapabilities{},
		List:  &acp.SessionListCapabilities{},
	}
	if !b.opts.Ephemeral {
		caps.Resume = &acp.SessionResumeCapabilities{}
	}
	return acp.InitializeResponse{
		ProtocolVersion: acp.ProtocolVersionNumber,
		AgentCapabilities: acp.AgentCapabilities{
			SessionCapabilities: caps,
			Meta:                agentFieldsMeta(fields...),
		},
		AgentInfo:   &acp.Implementation{Name: b.opts.name() + "-" + b.cli, Version: b.opts.version()},
		AuthMethods: []acp.AuthMethod{},
	}
}

// add records a session; one it replaces (a resume) is returned.
func (b *base[S]) add(id acp.SessionId, s S) (S, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	old, had := b.sessions[id]
	if !had {
		b.order = append(b.order, id)
	}
	b.sessions[id] = s
	return old, had
}

func (b *base[S]) get(id acp.SessionId) (S, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.sessions[id]
	if !ok {
		return s, acp.NewRequestError(-32002, "Resource not found", map[string]any{"sessionId": id})
	}
	return s, nil
}

// remove forgets a session.
func (b *base[S]) remove(id acp.SessionId) (S, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.sessions[id]
	delete(b.sessions, id)
	b.order = slices.DeleteFunc(b.order, func(o acp.SessionId) bool { return o == id })
	return s, ok
}

// Authenticate implements acp.Agent. The CLI authenticates itself.
func (b *base[S]) Authenticate(context.Context, acp.AuthenticateRequest) (acp.AuthenticateResponse, error) {
	return acp.AuthenticateResponse{}, nil
}

// Logout implements acp.Agent.
func (b *base[S]) Logout(context.Context, acp.LogoutRequest) (acp.LogoutResponse, error) {
	return acp.LogoutResponse{}, acp.NewMethodNotFound(acp.AgentMethodLogout)
}

// SetSessionMode implements acp.Agent. Modes are not offered (ACP v2 removes
// them); the permission policy is the client's.
func (b *base[S]) SetSessionMode(context.Context, acp.SetSessionModeRequest) (acp.SetSessionModeResponse, error) {
	return acp.SetSessionModeResponse{}, acp.NewMethodNotFound(acp.AgentMethodSessionSetMode)
}

// SetSessionConfigOption implements acp.Agent. No options are offered.
func (b *base[S]) SetSessionConfigOption(context.Context, acp.SetSessionConfigOptionRequest) (acp.SetSessionConfigOptionResponse, error) {
	return acp.SetSessionConfigOptionResponse{}, acp.NewInvalidParams(map[string]any{"error": "no config options"})
}

// ListSessions implements acp.Agent: the sessions of this adapter.
func (b *base[S]) ListSessions(_ context.Context, p acp.ListSessionsRequest) (acp.ListSessionsResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []acp.SessionInfo{}
	for _, id := range b.order {
		s, ok := b.sessions[id]
		if !ok || (p.Cwd != nil && *p.Cwd != s.dir()) {
			continue
		}
		out = append(out, acp.SessionInfo{SessionId: id, Cwd: s.dir()})
	}
	return acp.ListSessionsResponse{Sessions: out}, nil
}

// CloseSession implements acp.Agent: it stops the session's CLI and forgets
// the session. What the CLI saved of it stays in the CLI's history.
func (b *base[S]) CloseSession(_ context.Context, p acp.CloseSessionRequest) (acp.CloseSessionResponse, error) {
	if s, ok := b.remove(p.SessionId); ok {
		s.close()
	}
	return acp.CloseSessionResponse{}, nil
}

// DeleteSession implements acp.Agent, as CloseSession: the CLI keeps its own
// record.
func (b *base[S]) DeleteSession(ctx context.Context, p acp.DeleteSessionRequest) (acp.DeleteSessionResponse, error) {
	_, err := b.CloseSession(ctx, acp.CloseSessionRequest{SessionId: p.SessionId})
	return acp.DeleteSessionResponse{}, err
}

// Close implements Adapter.
func (b *base[S]) Close() error {
	b.mu.Lock()
	all := make([]S, 0, len(b.sessions))
	for _, id := range b.order {
		all = append(all, b.sessions[id])
	}
	b.sessions = map[acp.SessionId]S{}
	b.order = nil
	b.mu.Unlock()
	for _, s := range all {
		s.close()
	}
	return nil
}

// Exited implements Adapter.
func (b *base[S]) Exited() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.sessions) == 0 {
		return false
	}
	for _, s := range b.sessions {
		if !s.stopped() {
			return false
		}
	}
	return true
}

// checkCwd refuses a session directory that is not absolute.
func checkCwd(cwd string) error {
	if !filepath.IsAbs(cwd) {
		return acp.NewInvalidParams(map[string]any{"error": "cwd must be an absolute path"})
	}
	return nil
}

// errEphemeral is the answer to session/resume of an ephemeral adapter.
func errEphemeral() error {
	return acp.NewMethodNotFound(acp.AgentMethodSessionResume)
}

// promptText joins a prompt's text and resource blocks. Images and audio are
// refused: the adapters do not advertise them.
func promptText(blocks []acp.ContentBlock) (string, error) {
	var parts []string
	for _, b := range blocks {
		switch {
		case b.Text != nil:
			parts = append(parts, b.Text.Text)
		case b.ResourceLink != nil:
			parts = append(parts, b.ResourceLink.Uri)
		case b.Resource != nil && b.Resource.Resource.TextResourceContents != nil:
			parts = append(parts, b.Resource.Resource.TextResourceContents.Text)
		default:
			return "", acp.NewInvalidParams(map[string]any{"error": "only text prompts are supported"})
		}
	}
	return strings.Join(parts, "\n\n"), nil
}

// toolInfo is how a CLI's tool call is described in ACP.
type toolInfo struct {
	title     string
	kind      acp.ToolKind
	locations []acp.ToolCallLocation
}

// absPath resolves a tool's path argument as the CLIs do: ~ is the home
// directory, and a relative path is relative to cwd.
func absPath(p, cwd string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[1:])
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	return filepath.Clean(p)
}

// allowOptions are the options every permission request offers.
var allowOptions = []acp.PermissionOption{
	{OptionId: "allow", Name: "Allow", Kind: acp.PermissionOptionKindAllowOnce},
	{OptionId: "reject", Name: "Reject", Kind: acp.PermissionOptionKindRejectOnce},
}

// refused is the reason the model is given for a refusal when the client
// gives none.
const refused = "The client's permission policy refused this action."

// ask asks the client whether a tool call may run, for as long as life lasts.
// It returns the answer and, for a refusal, the reason to give the model.
func ask(life context.Context, c Client, sid acp.SessionId, call acp.ToolCallUpdate) (bool, string) {
	if c == nil {
		return false, refused
	}
	if call.ToolCallId == "" {
		id, _ := newUUID()
		call.ToolCallId = acp.ToolCallId("perm-" + id)
	}
	resp, err := c.RequestPermission(life, acp.RequestPermissionRequest{SessionId: sid, ToolCall: call, Options: allowOptions})
	if err != nil || resp.Outcome.Selected == nil {
		return false, refused
	}
	if resp.Outcome.Selected.OptionId == "allow" {
		return true, ""
	}
	return false, refusalReason(resp.Meta, refused)
}

// mcpTitle names an MCP tool call for the user: "server: tool".
func mcpTitle(server, tool string) string { return server + ": " + tool }

// cutMCP splits a tool name of the form mcp__<server>__<tool>.
func cutMCP(name string) (server, tool string, ok bool) {
	rest, ok := strings.CutPrefix(name, "mcp__")
	if !ok {
		return "", "", false
	}
	server, tool, ok = strings.Cut(rest, "__")
	return server, tool, ok && server != "" && tool != ""
}

// mcpToolName is the part of a server's name the CLIs put into its tools'
// names: letters, digits, _ and -, everything else as _.
func mcpToolName(server string) string {
	return strings.Map(func(r rune) rune {
		if r == '_' || r == '-' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '_'
	}, server)
}

// stdioServers returns a session's MCP servers. Only stdio servers are
// offered: the adapters do not advertise HTTP or SSE.
func stdioServers(servers []acp.McpServer) ([]acp.McpServerStdio, error) {
	var out []acp.McpServerStdio
	seen := map[string]bool{}
	for _, s := range servers {
		if s.Stdio == nil {
			return nil, acp.NewInvalidParams(map[string]any{"error": "only stdio MCP servers are supported"})
		}
		name := s.Stdio.Name
		if name == "" || strings.ContainsAny(name, "\x00\n\r") {
			return nil, acp.NewInvalidParams(map[string]any{"error": fmt.Sprintf("MCP server name %q is not valid", name)})
		}
		if seen[mcpToolName(name)] {
			return nil, acp.NewInvalidParams(map[string]any{"error": fmt.Sprintf("two MCP servers are named %q", name)})
		}
		seen[mcpToolName(name)] = true
		out = append(out, *s.Stdio)
	}
	return out, nil
}

// envMap is a server's environment as a map.
func envMap(vars []acp.EnvVariable) map[string]string {
	env := map[string]string{}
	for _, e := range vars {
		env[e.Name] = e.Value
	}
	return env
}

// trusted reports whether a tool is one of the session's MCP servers' tools
// that run without asking.
func trusted(opts Options, servers []acp.McpServerStdio, tool string) bool {
	if !opts.TrustMCP {
		return false
	}
	server, _, ok := cutMCP(tool)
	if !ok {
		return false
	}
	return slices.ContainsFunc(servers, func(s acp.McpServerStdio) bool { return mcpToolName(s.Name) == server })
}

// resultText is a tool result's text: a string, or its text blocks joined.
func resultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		var parts []string
		for _, b := range blocks {
			if b.Type == "text" {
				parts = append(parts, b.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " …"
	}
	return s
}

func rawOrEmpty(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("{}")
	}
	return raw
}

// usage builds the adapters' usage buckets (see the package documentation).
func usage(input, output, cacheRead, cacheWrite int64, thought *int64) *acp.Usage {
	return &acp.Usage{
		InputTokens:       input,
		OutputTokens:      output,
		CachedReadTokens:  &cacheRead,
		CachedWriteTokens: &cacheWrite,
		ThoughtTokens:     thought,
		TotalTokens:       input + cacheRead + cacheWrite + output,
	}
}

// writePrivate writes a file only its owner can read, failing if it exists.
func writePrivate(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// newUUID returns a random (version 4) UUID: the CLIs' session ids must be
// UUIDs.
func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return false
			}
		}
	}
	return true
}

// proc is a running CLI: its input, its stderr's tail, and a channel closed
// once it exited and was waited for.
type proc struct {
	cmd    *exec.Cmd
	stderr *tail
	exited chan struct{}
	trace  io.Writer

	mu    sync.Mutex
	stdin io.WriteCloser
}

// startProc starts cmd and hands each line it writes on stdout to line, in
// order, until it exits; then done, if set, runs with the process.
func startProc(cmd *exec.Cmd, trace io.Writer, line func([]byte), done func(*proc)) (*proc, error) {
	p := &proc{cmd: cmd, stderr: &tail{max: 8 << 10}, exited: make(chan struct{}), trace: trace}
	cmd.Stderr = p.stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", cmd.Path, err)
	}
	p.stdin = stdin
	go func() {
		defer func() {
			_ = cmd.Wait()
			close(p.exited)
			if done != nil {
				done(p)
			}
		}()
		readLines(stdout, trace, line)
	}()
	return p, nil
}

// readLines splits r on LF only (a JSON string may hold U+2028 and U+2029)
// and hands each non-empty line on.
func readLines(r io.Reader, trace io.Writer, line func([]byte)) {
	buf := make([]byte, 0, 64<<10)
	chunk := make([]byte, 64<<10)
	for {
		n, err := r.Read(chunk)
		buf = append(buf, chunk[:n]...)
		for {
			i := slices.Index(buf, '\n')
			if i < 0 {
				break
			}
			l := buf[:i]
			if trace != nil {
				_, _ = trace.Write(buf[:i+1])
			}
			if len(strings.TrimSpace(string(l))) > 0 {
				line(slices.Clone(l))
			}
			buf = buf[i+1:]
		}
		if err != nil {
			if len(strings.TrimSpace(string(buf))) > 0 {
				line(buf)
			}
			return
		}
		if len(buf) == 0 {
			buf = make([]byte, 0, 64<<10)
		}
	}
}

// send writes v as one JSON line.
func (p *proc) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stdin == nil {
		return errNotRunning
	}
	_, err = p.stdin.Write(append(b, '\n'))
	return err
}

var errNotRunning = fmt.Errorf("the CLI is not running")

func (p *proc) running() bool {
	if p == nil {
		return false
	}
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

// stop closes the CLI's input, which the CLIs take as an orderly shutdown,
// and kills its process group if it is still running after grace.
func (p *proc) stop(grace time.Duration) {
	if p == nil {
		return
	}
	p.mu.Lock()
	stdin := p.stdin
	p.stdin = nil
	p.mu.Unlock()
	if stdin != nil {
		_ = stdin.Close()
	}
	select {
	case <-p.exited:
	case <-time.After(grace):
		kill(p.cmd)
		<-p.exited
	}
}

// stderrNote is the CLI's last stderr output, on a line of its own.
func (p *proc) stderrNote() string {
	if p == nil {
		return ""
	}
	if t := strings.TrimSpace(p.stderr.String()); t != "" {
		return "\n" + t
	}
	return ""
}

// tail keeps the last max bytes written to it.
type tail struct {
	mu  sync.Mutex
	max int
	b   []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = append([]byte(nil), t.b[len(t.b)-t.max:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.ToValidUTF8(string(t.b), "�")
}

// ms is a duration in milliseconds, rounded up, so a turn that took under a
// millisecond still reports one.
func ms(d time.Duration) int64 { return (d + time.Millisecond - 1).Milliseconds() }
