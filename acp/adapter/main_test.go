// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package adapter

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/require"

	"go.mondoo.com/cnspec/acp/acpconn"
)

// The test binary stands in for the CLIs: run with ACP_FAKE_CLI set to
// claude, codex or pi, it speaks that CLI's protocol (fakeClaude, fakeCodex,
// fakePi). It records its command line and what it was asked in
// $ACP_FAKE_RECORD. With $ACP_FAKE_FIXTURE set, it answers every prompt by
// replaying that recorded transcript of the real CLI instead.
const (
	envFake    = "ACP_FAKE_CLI"
	envRecord  = "ACP_FAKE_RECORD"
	envFixture = "ACP_FAKE_FIXTURE"
)

func TestMain(m *testing.M) {
	switch os.Getenv(envFake) {
	case ClaudeCode:
		fakeClaude()
		os.Exit(0)
	case CodexCLI:
		fakeCodex()
		os.Exit(0)
	case PiCLI:
		fakePi()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// argAfter is the argument after flag in the fake's command line.
func argAfter(flag string) string {
	for i, a := range os.Args {
		if a == flag && i+1 < len(os.Args) {
			return os.Args[i+1]
		}
	}
	return ""
}

// logLine appends a line to the fake's record.
func logLine(s string) {
	f, err := os.OpenFile(os.Getenv(envRecord), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600)
	if err == nil {
		_, _ = f.WriteString("\n" + s)
		_ = f.Close()
	}
}

// stdinLines delivers the fake's input lines, decoded.
func stdinLines() chan map[string]any {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 1<<20)
	lines := make(chan map[string]any)
	go func() {
		for in.Scan() {
			var m map[string]any
			if json.Unmarshal(in.Bytes(), &m) == nil {
				lines <- m
			}
		}
		close(lines)
	}()
	return lines
}

// fixtureLines are the lines of the fixture the fake replays.
// fixturePath is a fixture's absolute path: the fake CLI runs in the
// session's directory.
func fixturePath(t *testing.T, name string) string {
	p, err := filepath.Abs(filepath.Join("testdata", name))
	require.NoError(t, err)
	return p
}

func fixtureLines() []string {
	data, err := os.ReadFile(os.Getenv(envFixture))
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// replay writes a fixture's lines. In a cancel fixture it stops after the
// first streamed text and waits until stop says the turn was interrupted.
func replay(lines []string, skip func(string) bool, isText func(string) bool, stop func()) {
	cancel := strings.Contains(os.Getenv(envFixture), "cancel")
	stopped := false
	for _, l := range lines {
		if skip != nil && skip(l) {
			continue
		}
		_, _ = os.Stdout.WriteString(l + "\n")
		if cancel && !stopped && isText(l) {
			stop()
			stopped = true
		}
	}
}

// testClient is an ACP client that allows edits and refuses everything else,
// and records what it was sent.
type testClient struct {
	mu      sync.Mutex
	asked   []string // "<tool>:<kind>"
	partial []string // permission requests without a title, kind or input
	updates []acp.SessionUpdate
	reason  string // sent as the refusal reason, if set
}

func (c *testClient) RequestPermission(_ context.Context, p acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
	name, _ := p.ToolCall.Name.Value()
	kind, _ := p.ToolCall.Kind.Value()
	_, hasTitle := p.ToolCall.Title.Value()
	_, hasInput := p.ToolCall.RawInput.Value()
	c.mu.Lock()
	c.asked = append(c.asked, name+":"+string(kind))
	if !hasTitle || kind == "" || !hasInput {
		c.partial = append(c.partial, name)
	}
	c.mu.Unlock()
	want := acp.PermissionOptionKindRejectOnce
	if kind == acp.ToolKindEdit {
		want = acp.PermissionOptionKindAllowOnce
	}
	for _, o := range p.Options {
		if o.Kind == want {
			resp := acp.RequestPermissionResponse{Outcome: acp.NewRequestPermissionOutcomeSelected(o.OptionId)}
			c.mu.Lock()
			if c.reason != "" && want == acp.PermissionOptionKindRejectOnce {
				resp.Meta = acp.Meta{MetaReason: json.RawMessage(strconv.Quote(c.reason))}
			}
			c.mu.Unlock()
			return resp, nil
		}
	}
	return acp.RequestPermissionResponse{Outcome: acp.NewRequestPermissionOutcomeCancelled()}, nil
}

// assertComplete checks that every permission request described its call in
// full: a client can judge it without the call's earlier updates, which a
// streaming CLI sends before the input is known.
func (c *testClient) assertComplete(t *testing.T) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	require.NotEmpty(t, c.asked, "no permission was asked")
	require.Empty(t, c.partial, "permission requests without a title, kind or input")
}

func (c *testClient) SessionUpdate(_ context.Context, n acp.SessionNotification) error {
	c.mu.Lock()
	c.updates = append(c.updates, n.Update)
	c.mu.Unlock()
	return nil
}

func (c *testClient) CreateElicitation(context.Context, acp.CreateElicitationRequest) (acp.CreateElicitationResponse, error) {
	return acp.CreateElicitationResponse{}, nil
}
func (c *testClient) CompleteElicitation(context.Context, acp.CompleteElicitationNotification) error {
	return nil
}
func (c *testClient) ReadTextFile(context.Context, acp.ReadTextFileRequest) (acp.ReadTextFileResponse, error) {
	return acp.ReadTextFileResponse{}, acp.NewMethodNotFound("fs/read_text_file")
}
func (c *testClient) WriteTextFile(context.Context, acp.WriteTextFileRequest) (acp.WriteTextFileResponse, error) {
	return acp.WriteTextFileResponse{}, acp.NewMethodNotFound("fs/write_text_file")
}
func (c *testClient) CreateTerminal(context.Context, acp.CreateTerminalRequest) (acp.CreateTerminalResponse, error) {
	return acp.CreateTerminalResponse{}, acp.NewMethodNotFound("terminal/create")
}
func (c *testClient) KillTerminal(context.Context, acp.KillTerminalRequest) (acp.KillTerminalResponse, error) {
	return acp.KillTerminalResponse{}, nil
}
func (c *testClient) TerminalOutput(context.Context, acp.TerminalOutputRequest) (acp.TerminalOutputResponse, error) {
	return acp.TerminalOutputResponse{}, nil
}
func (c *testClient) ReleaseTerminal(context.Context, acp.ReleaseTerminalRequest) (acp.ReleaseTerminalResponse, error) {
	return acp.ReleaseTerminalResponse{}, nil
}
func (c *testClient) WaitForTerminalExit(context.Context, acp.WaitForTerminalExitRequest) (acp.WaitForTerminalExitResponse, error) {
	return acp.WaitForTerminalExitResponse{}, nil
}

// text is the agent message text the client got.
func (c *testClient) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b strings.Builder
	for _, u := range c.updates {
		if u.AgentMessageChunk != nil && u.AgentMessageChunk.Content.Text != nil {
			b.WriteString(u.AgentMessageChunk.Content.Text.Text)
		}
	}
	return b.String()
}

// lastMessage is the text of the last agent message the client got, told
// apart from earlier ones by its message id. It fails the test if a chunk
// came without one.
func (c *testClient) lastMessage(t *testing.T) string {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	var id acp.MessageId
	var b strings.Builder
	for _, u := range c.updates {
		m := u.AgentMessageChunk
		if m == nil || m.Content.Text == nil {
			continue
		}
		require.NotNil(t, m.MessageId, "a message chunk without a message id")
		if *m.MessageId != id {
			id = *m.MessageId
			b.Reset()
		}
		b.WriteString(m.Content.Text.Text)
	}
	return b.String()
}

// statuses are the last status of each tool call the client was told about,
// and the tool calls in the order they started.
func (c *testClient) statuses() (map[acp.ToolCallId]acp.ToolCallStatus, []*acp.SessionUpdateToolCall) {
	c.mu.Lock()
	defer c.mu.Unlock()
	status := map[acp.ToolCallId]acp.ToolCallStatus{}
	var starts []*acp.SessionUpdateToolCall
	for _, u := range c.updates {
		switch {
		case u.ToolCall != nil:
			status[u.ToolCall.ToolCallId] = u.ToolCall.Status
			starts = append(starts, u.ToolCall)
		case u.ToolCallUpdate != nil:
			if s, ok := u.ToolCallUpdate.Status.Value(); ok {
				status[u.ToolCallUpdate.ToolCallId] = s
			}
		}
	}
	return status, starts
}

// served is an adapter, backed by a fake CLI, served to a test client over
// pipes.
type served struct {
	conn   *acp.ClientSideConnection
	client *testClient
	record string // the fake's record file
}

// serve serves the adapter for cli, backed by the fake, with opts.
func serve(t *testing.T, cli string, opts Options) *served {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(t.TempDir(), "record")
	t.Setenv(envFake, cli)
	t.Setenv(envRecord, record)
	opts.Command = []string{exe}
	if opts.TempDir == "" {
		opts.TempDir = t.TempDir()
	}
	a, err := New(cli, opts)
	if err != nil {
		t.Fatal(err)
	}

	c2aR, c2aW := io.Pipe()
	a2cR, a2cW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = Serve(ctx, a, c2aR, a2cW)
		close(done)
	}()
	client := &testClient{}
	conn := acpconn.NewClientSide(client, c2aW, a2cR)
	t.Cleanup(func() {
		cancel()
		_ = c2aW.Close()
		_ = a2cW.Close()
		<-done
	})
	if _, err := conn.Initialize(context.Background(), acp.InitializeRequest{ProtocolVersion: acp.ProtocolVersionNumber}); err != nil {
		t.Fatal(err)
	}
	return &served{conn: conn, client: client, record: record}
}

func (s *served) recorded() string {
	b, _ := os.ReadFile(s.record)
	return string(b)
}

func (s *served) newSession(t *testing.T, cwd string, servers []acp.McpServer, meta acp.Meta) acp.SessionId {
	t.Helper()
	if servers == nil {
		servers = []acp.McpServer{}
	}
	sess, err := s.conn.NewSession(context.Background(), acp.NewSessionRequest{Cwd: cwd, McpServers: servers, Meta: meta})
	if err != nil {
		t.Fatal(err)
	}
	return sess.SessionId
}

func (s *served) prompt(t *testing.T, id acp.SessionId, text string) acp.PromptResponse {
	t.Helper()
	resp, err := s.conn.Prompt(context.Background(), acp.PromptRequest{SessionId: id, Prompt: []acp.ContentBlock{acp.TextBlock(text)}})
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// testServers is the MCP server a client passes in session/new, with an
// environment that must stay off the command line.
func testServers() []acp.McpServer {
	return []acp.McpServer{{Stdio: &acp.McpServerStdio{
		Name: "scanner", Command: "/opt/scanner", Args: []string{"mcp"},
		Env: []acp.EnvVariable{{Name: "SCANNER_TOKEN_FILE", Value: "/run/private/token"}},
	}}}
}

// lineAfter is the line after flag in a recorded command line.
func lineAfter(record, flag string) string {
	lines := strings.Split(record, "\n")
	for i, l := range lines {
		if l == flag && i+1 < len(lines) {
			return lines[i+1]
		}
	}
	return ""
}
