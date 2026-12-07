// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"go.mondoo.com/cnspec"
	"go.mondoo.com/cnspec/acp/adapter"
	"go.mondoo.com/cnspec/internal/acpconn"
)

// ProtocolVersion is the ACP version cnspec implements.
const ProtocolVersion = acp.ProtocolVersionNumber

// Agent is the agent side of ACP as cnspec uses it: a native agent over
// stdio, or an in-process adapter for a CLI without an ACP mode.
type Agent interface {
	Initialize(ctx context.Context, req acp.InitializeRequest) (acp.InitializeResponse, error)
	NewSession(ctx context.Context, req acp.NewSessionRequest) (acp.NewSessionResponse, error)
	Prompt(ctx context.Context, req acp.PromptRequest) (acp.PromptResponse, error)
	Cancel(ctx context.Context, n acp.CancelNotification) error
	Close() error
}

// Sink receives what an agent sends the client.
type Sink interface {
	SessionUpdate(ctx context.Context, n acp.SessionNotification) error
	RequestPermission(ctx context.Context, req acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error)
}

// Events a session delivers to the UI.
type (
	// UpdateEvent is a session/update from the agent.
	UpdateEvent struct{ Update acp.SessionUpdate }
	// PermissionEvent asks the user; send the chosen option id, or "" to
	// reject, on Reply.
	PermissionEvent struct {
		Request acp.RequestPermissionRequest
		Reply   chan<- acp.PermissionOptionId
	}
	// TurnDoneEvent ends a prompt.
	TurnDoneEvent struct {
		Stop acp.StopReason
		Err  error
	}
	// ClosedEvent reports that the agent went away.
	ClosedEvent struct{ Err error }
)

// Session is one conversation with an agent.
type Session struct {
	Agent   Found
	agent   Agent
	id      acp.SessionId
	events  chan any
	done    chan struct{} // closed by Close: no one reads events after
	closed  sync.Once
	mu      sync.Mutex
	turn    context.CancelFunc
	started bool
}

// How long an agent may take to answer initialize and session/new; tests
// shorten them.
var (
	InitTimeout    = 30 * time.Second
	SessionTimeout = 30 * time.Second
)

// within runs call and gives up when ctx ends, even if call does not watch
// ctx: an agent that never answers must not hang the start.
func within[T any](ctx context.Context, call func() (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := call()
		done <- result{v, err}
	}()
	select {
	case r := <-done:
		return r.v, r.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

// Alive tells whether the agent's process still runs.
func (s *Session) Alive() bool {
	if e, ok := s.agent.(interface{ Exited() bool }); ok {
		return !e.Exited()
	}
	return true
}

// AuthProblem tells whether an agent's error asks the user to sign in.
func AuthProblem(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, k := range []string{"not logged in", "please run /login", "log in", "login", "sign in", "authenticate", "authentication", "unauthorized", "invalid api key", "api key", "401", "credentials"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// Opener starts an agent with the launcher's private directory dir; tests
// replace it.
type Opener func(f Found, dir string, sink Sink) (Agent, error)

// adapterTrace, when set, gets every line the adapted CLIs write (tests
// record transcripts with it).
var adapterTrace io.Writer

// adapterOptions restrict an adapted CLI the way cnspec ui runs agents: no
// built-in tools, only cnspec's MCP server, whose tools need no approval
// (they read, or open a form the user confirms; queries that run commands
// ask the user themselves), nothing saved, generated files in the
// launcher's private directory.
func adapterOptions(f Found, dir string) (adapter.Options, error) {
	opts := adapter.Options{
		Command:             []string{f.Path},
		Tools:               adapter.NoTools,
		TrustMCP:            true,
		Ephemeral:           true,
		ReplaceSystemPrompt: true,
		Name:                "cnspec",
		Version:             cnspec.GetVersion(),
		TempDir:             dir,
		StopTimeout:         time.Second,
		Trace:               adapterTrace,
	}
	if f.Config != nil {
		env, err := f.Config(dir)
		if err != nil {
			return opts, err
		}
		opts.Env = env
	}
	return opts, nil
}

// Open starts the agent's process: its ACP mode, or its adapter.
func Open(f Found, dir string, sink Sink) (Agent, error) {
	switch f.Adapter {
	case adapterClaude, adapterCodex, adapterPi:
		opts, err := adapterOptions(f, dir)
		if err != nil {
			return nil, err
		}
		a, err := adapter.New(f.Adapter, opts)
		if err != nil {
			return nil, err
		}
		a.SetClient(sink)
		return a, nil
	case adapterOpenAI:
		if f.LLM == nil {
			return nil, fmt.Errorf("%s has no model server", f.Name)
		}
		return newLLMAdapter(f, dir, sink), nil
	}
	return startNative(f, dir, sink)
}

// Start opens a session: initialize, then session/new with cnspec's tools.
// dir is the launcher's private directory (Listener.Dir); the agent works
// in its empty WorkDir.
func Start(ctx context.Context, open Opener, f Found, dir string, tools StdioServer) (*Session, error) {
	s := &Session{Agent: f, events: make(chan any, 512), done: make(chan struct{})}
	cwd := WorkDir(dir)
	a, err := open(f, dir, s)
	if err != nil {
		return nil, err
	}
	s.agent = a
	ictx, cancel := context.WithTimeout(ctx, InitTimeout)
	defer cancel()
	init, err := within(ictx, func() (acp.InitializeResponse, error) {
		return a.Initialize(ictx, acp.InitializeRequest{
			ProtocolVersion: ProtocolVersion,
			// No ACP file system and no terminal: the agent acts through the tools.
			ClientCapabilities: acp.ClientCapabilities{},
			ClientInfo:         &acp.Implementation{Name: "cnspec", Version: cnspec.GetVersion()},
		})
	})
	if err != nil {
		a.Close()
		if ictx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
			return nil, fmt.Errorf("%s did not answer within %s", f.Name, InitTimeout)
		}
		return nil, fmt.Errorf("%s did not start: %w", f.Name, err)
	}
	if init.ProtocolVersion != ProtocolVersion {
		a.Close()
		return nil, fmt.Errorf("%s speaks ACP version %d, cnspec speaks %d", f.Name, init.ProtocolVersion, ProtocolVersion)
	}
	sctx, cancel2 := context.WithTimeout(ctx, SessionTimeout)
	defer cancel2()
	req := acp.NewSessionRequest{Cwd: cwd, McpServers: []acp.McpServer{tools.acp()}}
	if f.SystemPrompt && f.Adapter == adapterPi {
		// the adapter puts the instructions in place of pi's system prompt
		if req.Meta, err = (adapter.AgentDefinition{Name: "cnspec", Prompt: Instructions(false)}).Meta(); err != nil {
			a.Close()
			return nil, err
		}
	}
	sess, err := within(sctx, func() (acp.NewSessionResponse, error) {
		return a.NewSession(sctx, req)
	})
	if err != nil {
		a.Close()
		if sctx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
			return nil, fmt.Errorf("%s did not open a session within %s", f.Name, SessionTimeout)
		}
		return nil, fmt.Errorf("%s could not open a session: %w", f.Name, err)
	}
	s.id = sess.SessionId
	return s, nil
}

func (t StdioServer) acp() acp.McpServer {
	env := []acp.EnvVariable{}
	for _, k := range slices.Sorted(maps.Keys(t.Env)) {
		env = append(env, acp.EnvVariable{Name: k, Value: t.Env[k]})
	}
	return acp.McpServer{Stdio: &acp.McpServerStdio{Name: t.Name, Command: t.Command, Args: t.Args, Env: env}}
}

// Events delivers updates, permission requests and turn ends.
func (s *Session) Events() <-chan any { return s.events }

// Done is closed when the session closes.
func (s *Session) Done() <-chan struct{} { return s.done }

// send delivers an event, unless the session closed: then no one reads.
func (s *Session) send(ev any) bool {
	select {
	case s.events <- ev:
		return true
	case <-s.done:
		return false
	}
}

// Prompt sends a message and returns at once; the turn ends with a
// TurnDoneEvent. The first message of a session carries the instructions.
func (s *Session) Prompt(text string) {
	s.mu.Lock()
	if !s.started && !s.Agent.SystemPrompt { // else they are in its system prompt
		text = FirstPrompt(text, s.Agent.SkillsInstalled)
	} else {
		text = Clean(text)
	}
	s.started = true
	ctx, cancel := context.WithCancel(context.Background())
	s.turn = cancel
	s.mu.Unlock()
	go func() {
		defer cancel()
		resp, err := s.agent.Prompt(ctx, acp.PromptRequest{SessionId: s.id, Prompt: []acp.ContentBlock{acp.TextBlock(text)}})
		s.send(TurnDoneEvent{Stop: resp.StopReason, Err: err})
	}()
}

// Cancel asks the agent to stop the current turn.
func (s *Session) Cancel() {
	_ = s.agent.Cancel(context.Background(), acp.CancelNotification{SessionId: s.id})
}

// Close stops the agent.
func (s *Session) Close() error {
	s.mu.Lock()
	if s.turn != nil {
		s.turn()
	}
	s.mu.Unlock()
	s.closed.Do(func() { close(s.done) })
	return s.agent.Close()
}

// SessionUpdate implements Sink.
func (s *Session) SessionUpdate(_ context.Context, n acp.SessionNotification) error {
	s.send(UpdateEvent{Update: n.Update})
	return nil
}

// RequestPermission implements Sink: the UI asks the user.
func (s *Session) RequestPermission(ctx context.Context, req acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
	reply := make(chan acp.PermissionOptionId, 1)
	if !s.send(PermissionEvent{Request: req, Reply: reply}) {
		return acp.RequestPermissionResponse{Outcome: acp.NewRequestPermissionOutcomeCancelled()}, nil
	}
	select {
	case id := <-reply:
		if id == "" {
			return acp.RequestPermissionResponse{Outcome: rejectOutcome(req.Options)}, nil
		}
		return acp.RequestPermissionResponse{Outcome: acp.NewRequestPermissionOutcomeSelected(id)}, nil
	case <-ctx.Done():
	case <-s.done:
	}
	return acp.RequestPermissionResponse{Outcome: acp.NewRequestPermissionOutcomeCancelled()}, nil
}

// rejectOutcome picks the agent's reject-once option, or cancels.
func rejectOutcome(opts []acp.PermissionOption) acp.RequestPermissionOutcome {
	for _, o := range opts {
		if o.Kind == acp.PermissionOptionKindRejectOnce {
			return acp.NewRequestPermissionOutcomeSelected(o.OptionId)
		}
	}
	return acp.NewRequestPermissionOutcomeCancelled()
}

// AllowOnce returns the agent's allow-once option, if it offers one.
func AllowOnce(opts []acp.PermissionOption) (acp.PermissionOptionId, bool) {
	for _, o := range opts {
		if o.Kind == acp.PermissionOptionKindAllowOnce {
			return o.OptionId, true
		}
	}
	return "", false
}

// native is an agent with an ACP mode, over its stdio.
type native struct {
	*acp.ClientSideConnection
	cmd    *exec.Cmd
	stderr *tail
	done   chan struct{} // closed when the process exited
}

// Exited tells whether the process exited.
func (n *native) Exited() bool {
	if n.done == nil {
		return false
	}
	select {
	case <-n.done:
		return true
	default:
		return false
	}
}

func startNative(f Found, dir string, sink Sink) (Agent, error) {
	cmd, err := command(f, dir)
	if err != nil {
		return nil, err
	}
	n := &native{cmd: cmd, stderr: &tail{}}
	cmd.Stderr = n.stderr
	stdin, stdout, done, err := startPiped(cmd)
	if err != nil {
		return nil, err
	}
	n.done = done
	n.ClientSideConnection = acpconn.NewClientSide(client{sink}, stdin, stdout)
	return n, nil
}

func (n *native) Initialize(ctx context.Context, req acp.InitializeRequest) (acp.InitializeResponse, error) {
	resp, err := n.ClientSideConnection.Initialize(ctx, req)
	if err != nil { // the agent quit: what it said on stderr is read once it exited
		select {
		case <-n.done:
		case <-time.After(time.Second):
		}
	}
	if err != nil && n.stderr.String() != "" {
		err = fmt.Errorf("%w: %s", err, n.stderr.String())
	}
	return resp, err
}

func (n *native) Close() error {
	if n.cmd == nil {
		return nil
	}
	kill(n.cmd)
	<-n.done
	return nil
}

// client is the client side of the connection: updates and permission
// requests go to the sink; files and terminals are refused, since cnspec
// does not offer them.
type client struct{ sink Sink }

func (c client) SessionUpdate(ctx context.Context, n acp.SessionNotification) error {
	return c.sink.SessionUpdate(ctx, n)
}

func (c client) RequestPermission(ctx context.Context, req acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
	return c.sink.RequestPermission(ctx, req)
}

func (client) ReadTextFile(context.Context, acp.ReadTextFileRequest) (acp.ReadTextFileResponse, error) {
	return acp.ReadTextFileResponse{}, acp.NewMethodNotFound(acp.ClientMethodFsReadTextFile)
}

func (client) WriteTextFile(context.Context, acp.WriteTextFileRequest) (acp.WriteTextFileResponse, error) {
	return acp.WriteTextFileResponse{}, acp.NewMethodNotFound(acp.ClientMethodFsWriteTextFile)
}

func (client) CreateTerminal(context.Context, acp.CreateTerminalRequest) (acp.CreateTerminalResponse, error) {
	return acp.CreateTerminalResponse{}, acp.NewMethodNotFound(acp.ClientMethodTerminalCreate)
}

func (client) KillTerminal(context.Context, acp.KillTerminalRequest) (acp.KillTerminalResponse, error) {
	return acp.KillTerminalResponse{}, acp.NewMethodNotFound(acp.ClientMethodTerminalKill)
}

func (client) TerminalOutput(context.Context, acp.TerminalOutputRequest) (acp.TerminalOutputResponse, error) {
	return acp.TerminalOutputResponse{}, acp.NewMethodNotFound(acp.ClientMethodTerminalOutput)
}

func (client) ReleaseTerminal(context.Context, acp.ReleaseTerminalRequest) (acp.ReleaseTerminalResponse, error) {
	return acp.ReleaseTerminalResponse{}, acp.NewMethodNotFound(acp.ClientMethodTerminalRelease)
}

func (client) WaitForTerminalExit(context.Context, acp.WaitForTerminalExitRequest) (acp.WaitForTerminalExitResponse, error) {
	return acp.WaitForTerminalExitResponse{}, acp.NewMethodNotFound(acp.ClientMethodTerminalWaitForExit)
}

func (client) CreateElicitation(context.Context, acp.CreateElicitationRequest) (acp.CreateElicitationResponse, error) {
	return acp.CreateElicitationResponse{}, acp.NewMethodNotFound(acp.ClientMethodElicitationCreate)
}

func (client) CompleteElicitation(context.Context, acp.CompleteElicitationNotification) error {
	return nil
}

// tail keeps the last few KB written to it, for error messages.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 4096 {
		t.buf = t.buf[len(t.buf)-4096:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(string(t.buf)), "\n")
	return strings.Join(lines[max(len(lines)-3, 0):], " ")
}

// startPiped starts cmd with pipes to its stdin and from its stdout;
// exited is closed once it exited and was waited for.
func startPiped(cmd *exec.Cmd) (stdin io.WriteCloser, stdout io.ReadCloser, exited chan struct{}, err error) {
	if stdin, err = cmd.StdinPipe(); err != nil {
		return nil, nil, nil, err
	}
	if stdout, err = cmd.StdoutPipe(); err != nil {
		return nil, nil, nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, nil, nil, err
	}
	exited = make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	return stdin, stdout, exited, nil
}
