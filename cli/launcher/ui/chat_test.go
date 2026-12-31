// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"strings"
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/internal/reportfixture"
	"go.mondoo.com/cnspec/reports/reportdoc"
)

// fakeAgent answers every prompt with a message and a tool call; a prompt
// containing "permission" first asks for permission.
type fakeAgent struct {
	sink    agent.Sink
	mu      sync.Mutex
	prompts []string
	reply   acp.RequestPermissionOutcome
}

func (f *fakeAgent) Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{ProtocolVersion: agent.ProtocolVersion}, nil
}

func (f *fakeAgent) NewSession(context.Context, acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	return acp.NewSessionResponse{SessionId: "s"}, nil
}

func (f *fakeAgent) Prompt(ctx context.Context, req acp.PromptRequest) (acp.PromptResponse, error) {
	text := req.Prompt[0].Text.Text
	f.mu.Lock()
	f.prompts = append(f.prompts, text)
	f.mu.Unlock()
	send := func(u acp.SessionUpdate) { _ = f.sink.SessionUpdate(ctx, acp.SessionNotification{Update: u}) }
	if strings.Contains(text, "may I have permission") {
		resp, _ := f.sink.RequestPermission(ctx, acp.RequestPermissionRequest{
			ToolCall: acp.ToolCallUpdate{ToolCallId: "p", Title: acp.PatchSet("read /etc/shadow")},
			Options: []acp.PermissionOption{
				{OptionId: "ok", Name: "Allow", Kind: acp.PermissionOptionKindAllowOnce},
				{OptionId: "no", Name: "Reject", Kind: acp.PermissionOptionKindRejectOnce},
			},
		})
		f.reply = resp.Outcome
	}
	send(acp.StartToolCall("t1", "cnspec: list_checks", acp.WithStartStatus(acp.ToolCallStatusInProgress)))
	send(acp.UpdateToolCall("t1", acp.WithUpdateStatus(acp.ToolCallStatusCompleted)))
	send(acp.UpdateAgentMessageText("It is **fine**."))
	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
}

func (f *fakeAgent) Cancel(context.Context, acp.CancelNotification) error { return nil }
func (f *fakeAgent) Close() error                                         { return nil }

func agentModel(t testing.TB) (*model, *fakeAgent) {
	catalog := forms.Catalog(forms.Embedded())
	m := newModel(catalog, Options{})
	m.width, m.height = 100, 30
	m.start.setSize(100, 30)
	fake := &fakeAgent{}
	a := newAgentUI([]agent.Found{{Spec: agent.Spec{ID: "fake", Name: "Fake Agent"}}}, catalog, "/bin/cnspec")
	a.open = func(_ agent.Found, _ string, sink agent.Sink) (agent.Agent, error) {
		fake.sink = sink
		return fake, nil
	}
	m.setAgent(a)
	t.Cleanup(a.close)
	return m, fake
}

// pumpSession is pump for a model whose session may run already: then a
// new turn's events come through the command that waits for them, which
// bubbletea keeps; pumpSession keeps it per model the same way.
func pumpSession(t *testing.T, m *model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil && m.agent.busy {
		cmd = eventWaiters[m]
	}
	if _, kept := eventWaiters[m]; !kept {
		t.Cleanup(func() { delete(eventWaiters, m) })
	}
	eventWaiters[m] = pump(t, m, cmd)
}

// eventWaiters are the commands that wait for a session's next event, by
// model (the tests do not run in parallel).
var eventWaiters = map[*model]tea.Cmd{}

// pump runs commands until the turn ends or the agent asks the user; it
// returns the command that waits for the next event.
func pump(t *testing.T, m *model, cmd tea.Cmd) tea.Cmd {
	for i := 0; cmd != nil && i < 100; i++ {
		if i > 0 && (!m.agent.busy || m.agent.asking() != nil) {
			return cmd
		}
		msg := cmd()
		if b, ok := msg.(tea.BatchMsg); ok {
			require.LessOrEqual(t, len(b), 1)
			cmd = nil
			if len(b) == 1 {
				cmd = b[0]
			}
			continue
		}
		_, cmd = m.Update(msg)
	}
	return cmd
}

func fits(t *testing.T, view string, w, h int) {
	lines := strings.Split(view, "\n")
	assert.LessOrEqual(t, len(lines), h)
	for _, l := range lines {
		assert.LessOrEqual(t, ansi.StringWidth(l), w, l)
	}
}

func TestAgentFromHome(t *testing.T) {
	m, fake := agentModel(t)
	assert.Contains(t, ansi.Strip(m.View()), "Ask · MQL")
	assert.NotContains(t, ansi.Strip(m.View()), "Fake Agent", "the agent's name is a setting, not a headline")

	// home is the chat: the prompt has the keys
	require.True(t, m.dockFocus)
	for _, r := range "scan my cluster" {
		m.Update(key(string(r)))
	}
	assert.Contains(t, ansi.Strip(m.View()), "scan my cluster")
	_, cmd := m.Update(key("enter"))
	waiter := pump(t, m, cmd)

	assert.Equal(t, screenHome, m.screen)
	assert.True(t, m.chatOpen(), "home shows the conversation")
	require.Len(t, fake.prompts, 1)
	assert.True(t, strings.HasPrefix(fake.prompts[0], agent.Instructions(false)))
	assert.True(t, strings.HasSuffix(fake.prompts[0], "scan my cluster"))
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "› scan my cluster")
	assert.Contains(t, view, "⏺ list checks ›", "one plain line for the agent's tool calls")
	assert.NotContains(t, view, "cnspec: list_checks")
	assert.Contains(t, view, "It is fine.")
	fits(t, m.View(), 100, 30)

	// a follow-up that needs permission; esc rejects
	for _, r := range "may I have permission" {
		m.Update(key(string(r)))
	}
	m.Update(key("enter"))
	waiter = pump(t, m, waiter)
	require.NotNil(t, m.agent.asking())
	assert.Contains(t, ansi.Strip(m.View()), "The agent wants to use read /etc/shadow")
	m.Update(key("esc"))
	pump(t, m, waiter)
	require.NotNil(t, fake.reply.Selected)
	assert.Equal(t, acp.PermissionOptionId("no"), fake.reply.Selected.OptionId)
	assert.Contains(t, ansi.Strip(m.View()), "rejected: read /etc/shadow")
	assert.Equal(t, "may I have permission", fake.prompts[1], "follow-ups are sent as typed")

	// home is the bottom: esc goes nowhere, the conversation stays
	m.Update(key("esc"))
	assert.Equal(t, screenHome, m.screen)
	assert.True(t, m.dockFocus)
	assert.Contains(t, ansi.Strip(m.View()), "It is fine.")
	assert.NotNil(t, m.agent.session)
	fits(t, m.View(), 100, 30)
}

func TestAgentProposal(t *testing.T) {
	m, _ := agentModel(t)
	m.agent.expanded, m.dockFocus = true, true
	var sent tea.Msg
	m.agent.host.send = func(msg tea.Msg) { sent = msg }
	require.NoError(t, m.agent.host.Propose(agent.Proposal{
		Connector: connector(t, "k8s"), Values: map[string]string{"context": "prod"}, Reason: "CIS for your cluster",
	}))
	m.Update(sent)
	// the form waits as an offer: the agent never takes the screen
	require.Equal(t, screenHome, m.screen)
	assert.True(t, m.dockFocus)
	assert.Contains(t, ansi.Strip(m.View()), "Open the Kubernetes cluster form the agent proposed ›")
	m.Update(tap(t, m, "offer")())
	require.Equal(t, screenForm, m.screen)
	assert.Empty(t, m.agent.offers, "taken")
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "Proposed: CIS for your cluster")
	assert.Contains(t, view, "prod")
	m.Update(key("esc"))
	assert.Equal(t, screenHome, m.screen)
	assert.True(t, m.chatOpen() && m.dockFocus, "esc returns to the conversation")
}

// failingCheck opens a failed check with a remediation in the pane on a
// scan, and gives the pane the keys.
func failingCheck(t *testing.T, m *model) *agent.CheckData {
	t.Helper()
	require.NotNil(t, m.details)
	sp := m.details.scan
	require.NotNil(t, sp)
	for i, c := range sp.checks {
		if c.Outcome == reportdoc.OutcomeFail && c.Finding().Remediation != "" {
			sp.check = i
			m.focusPane(true)
			return &sp.checks[i]
		}
	}
	t.Fatal("no failing check with remediation")
	return nil
}

func TestFindingOf(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	var c *agent.CheckData
	for _, a := range agent.Assets(coll) {
		for i := range a.Checks {
			if c == nil && a.Checks[i].Outcome == reportdoc.OutcomeFail && a.Checks[i].Finding().Remediation != "" {
				c = &a.Checks[i]
			}
		}
	}
	require.NotNil(t, c)
	f := c.Finding()
	assert.NotEmpty(t, f.Title)
	assert.NotEmpty(t, f.MRN)
	assert.Equal(t, "FAIL", f.Outcome)
	assert.NotEmpty(t, f.Severity)
	assert.Equal(t, "ubuntu:24.04", f.Asset)
	assert.NotEmpty(t, f.Platform)
	assert.NotEmpty(t, f.Policies)
	assert.Equal(t, strings.TrimSpace(c.Assessment()), f.Result)
	assert.NotEmpty(t, f.Description)
	assert.NotEmpty(t, f.Remediation)
	assert.NotEmpty(t, f.MQL)
}

func TestAskAboutFinding(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	m, fake := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 50})
	m.showResults(coll)
	assert.Same(t, coll, m.agent.host.Report(), "the tools read the results opened")
	c := failingCheck(t, m)
	assert.Contains(t, ansi.Strip(m.View()), "a ask")

	_, cmd := m.Update(key("a"))
	pump(t, m, cmd)
	require.Equal(t, screenHome, m.screen)
	require.True(t, m.dockFocus)
	require.Len(t, fake.prompts, 1)
	p := fake.prompts[0]
	assert.Contains(t, p, "Check: "+c.Title())
	assert.Contains(t, p, "Description:")
	assert.Contains(t, p, "Remediation:")
	assert.Contains(t, p, "MQL query:")
	assert.True(t, strings.HasSuffix(p, agent.DefaultQuestion))

	for _, size := range [][2]int{{200, 50}, {120, 40}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		view := m.View()
		fits(t, view, size[0], size[1])
		plain := ansi.Strip(view)
		assert.Contains(t, plain, "This sends the finding's details")
		assert.Contains(t, plain, "about: "+c.Title()[:20])
	}
	assert.Equal(t, c.MRN(), m.checkOnScreen().MRN(), "the check stays open")
}

// A turn that streams without end is cut and cancelled; the next one starts
// from zero.
func TestStreamedTextLimit(t *testing.T) {
	m, _, _ := agentSession(t)
	a := m.agent
	before := len(a.entries)
	chunk := strings.Repeat("x", 64<<10)
	for range 200 {
		a.update(acp.UpdateAgentMessageText(chunk))
		a.update(acp.UpdateAgentThoughtText(chunk))
	}
	size := 0
	for _, e := range a.entries {
		size += e.size()
	}
	assert.LessOrEqual(t, size, maxStreamed+4096)
	assert.Equal(t, 1, strings.Count(dockText(m), "over 1 MB of text"))
	assert.Greater(t, len(a.entries), before)

	a.ask("again")
	a.update(acp.UpdateAgentMessageText("fine"))
	assert.Equal(t, "fine", a.entries[len(a.entries)-1].text)
}

func TestNoAgent(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	m := newModel(forms.Catalog(forms.Embedded()), Options{})
	m.width, m.height = 100, 30
	m.start.setSize(100, 30)
	assert.Contains(t, ansi.Strip(m.View()), "MQL · Connect an agent ›", "MQL, and the invite to ask")
	m.showResults(coll)
	failingCheck(t, m)
	m.Update(key("a"))
	assert.Equal(t, screenAgents, m.screen, "a opens the agents panel")
}

func TestToolWordsWithoutAName(t *testing.T) {
	for _, title := range []string{"", " ", "cnspec: "} {
		assert.Equal(t, "used a tool", (&agent.Registry{}).Did(title))
	}
}
