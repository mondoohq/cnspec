// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/internal/reportfixture"
	"go.mondoo.com/cnspec/reports/reportdoc"
)

// A tool's request to the UI: refused before the UI runs, answered while
// it does, and given up on when the UI does not answer or the call ends.
func TestHostRequest(t *testing.T) {
	h := &host{}
	_, err := request(context.Background(), h, "show results", time.Second,
		func(r chan string) tea.Msg { return nil })
	require.EqualError(t, err, "cnspec cannot show results right now")

	h.send = func(msg tea.Msg) {
		if r, ok := msg.(chan string); ok {
			r <- "done"
		}
	}
	got, err := request(context.Background(), h, "x", time.Second, func(r chan string) tea.Msg { return r })
	require.NoError(t, err)
	assert.Equal(t, "done", got)

	h.send = func(tea.Msg) {} // a UI that never answers
	_, err = request(context.Background(), h, "x", 10*time.Millisecond, func(r chan string) tea.Msg { return r })
	assert.ErrorIs(t, err, errNoAnswer)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = request(ctx, h, "x", time.Second, func(r chan string) tea.Msg { return r })
	assert.ErrorIs(t, err, context.Canceled)
}

// results calls the tool for an action as the results tool had them
// (get is query_details, show is show, the rest findings), as the agent
// would.
func results(t *testing.T, m *model, args string) (string, error) {
	t.Helper()
	var a struct{ Action string }
	require.NoError(t, json.Unmarshal([]byte(args), &a))
	name := map[string]string{"get": "query_details", "show": "show"}[a.Action]
	if name == "" {
		name = "findings"
	}
	return callTool(t, m, name, args)
}

// scanned is an agent session whose scan finished with the fixture report.
func scanned(t *testing.T) *model {
	m, _, _ := agentSession(t)
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	m.showResults(coll)
	m.closeDetails() // the user went back to the chat
	return m
}

// A form an agent proposes holds only values the user can read, and its
// reason is one line.
func TestProposeReadableForm(t *testing.T) {
	h := &host{}
	var sent []tea.Msg
	h.send = func(msg tea.Msg) { sent = append(sent, msg) }
	p := agent.Proposal{Connector: connector(t, "mcp"), Mode: "connect", Reason: "look\n\x1b[8m at\r\n it"}
	for _, v := range []string{"a\x1b[8m; b", "a\nb", "a \u202eb", "a\u200bb"} {
		p.Values = map[string]string{"server": v}
		assert.ErrorContains(t, h.Propose(p), `the value of "server" has line breaks`, "%q", v)
	}
	assert.Empty(t, sent)
	p.Values = map[string]string{"server": "größe --stdio"}
	require.NoError(t, h.Propose(p))
	require.Len(t, sent, 1)
	assert.Equal(t, "look [8m at it", sent[0].(agentFormMsg).reason)
}

func TestResultsToolNoScan(t *testing.T) {
	m, _, _ := agentSession(t)
	_, err := results(t, m, `{"action":"summary"}`)
	assert.ErrorContains(t, err, "no scan was started")
	m.agent.host.setScanning(true)
	_, err = results(t, m, `{"action":"show","status":"failed","reason":"r"}`)
	assert.ErrorContains(t, err, "a scan is running")
	assert.Equal(t, screenHome, m.screen)
}

func TestResultsToolShowCheck(t *testing.T) {
	m := scanned(t)
	out, err := results(t, m, `{"action":"list","status":"failed","limit":1}`)
	require.NoError(t, err)
	var l struct{ Checks []struct{ ID, Title string } }
	require.NoError(t, json.Unmarshal([]byte(out), &l))
	worst := l.Checks[0]

	m.dockFocus = true
	reason := "Anyone on the box can read it, so its secrets are not secret."
	out, err = results(t, m, `{"action":"show","check":"`+worst.ID+`","reason":"`+reason+`"}`)
	require.NoError(t, err, out)
	assert.Equal(t, screenHome, m.screen)
	assert.Nil(t, m.details, "it never opens by itself")
	assert.True(t, m.dockFocus, "the focus stays")
	assert.Empty(t, m.agent.offers, "no offer in the dock")
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "Finding  ✗ ")
	assert.Contains(t, view, worst.Title[:20])
	assert.Contains(t, view, "Anyone on the box can read it")
	assert.NotContains(t, view, "wants to show")
	openFinding(t, m)
	assert.NotZero(t, shownResults(m), "the results open")
	assert.True(t, m.dockFocus, "a tap on the card leaves the focus where it was")
	c := m.checkOnScreen()
	require.NotNil(t, c)
	assert.Equal(t, worst.Title, c.Title())
	assert.Equal(t, reportdoc.OutcomeFail, c.Outcome)
	assert.Contains(t, ansi.Strip(m.View()), worst.Title)
	assert.Contains(t, ansi.Strip(m.View()), "Findings › "+worst.Title[:10], "the crumbs")

	// a second show adds a second card; enter on a selected step opens it
	m.closeDetails()
	_, err = results(t, m, `{"action":"show","status":"failed","reason":"These failed."}`)
	require.NoError(t, err)
	require.Len(t, findings(m), 2, "cards add up, none replaced")
	m.agent.selectStep(-1)
	m.moveStep(-1) // alt+↑ selects the newest step: the results card
	assert.Equal(t, chatFinding, m.agent.entry(m.agent.selected()).kind)
	m.Update(key("enter")) // and enter opens it
	m.View()
	require.NotNil(t, m.details)
	assert.Nil(t, m.checkOnScreen(), "the results, not a check")
	assert.Equal(t, map[string]bool{tagState + "failed": true}, m.details.scan.on)
}

func TestResultsToolShowFilter(t *testing.T) {
	m := scanned(t)
	_, err := results(t, m, `{"action":"show","status":"passed","query":"permissions","reason":"r"}`)
	require.NoError(t, err)
	openFinding(t, m)
	p := m.details
	require.NotNil(t, p)
	assert.Equal(t, map[string]bool{tagState + "passed": true}, p.scan.on)
	assert.Equal(t, "permissions", p.filter)
	toPane(m) // tab: the pane takes the keys
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "filter: permissions")
	assert.Contains(t, view, "esc clear filter")
	// every check the list shows matches
	got := listed(m)
	require.NotEmpty(t, got)
	for _, i := range p.scan.rows {
		if i >= 0 {
			c := p.scan.checks[i]
			assert.Equal(t, reportdoc.OutcomePass, c.Outcome)
			assert.Contains(t, strings.ToLower(c.Title()), "permissions")
		}
	}
	assert.Less(t, len(got), len(p.scan.checks))

	// a tap on "esc clear filter" clears it
	lines := strings.Split(ansi.Strip(m.View()), "\n")
	last := len(lines) - 1
	for strings.TrimSpace(lines[last]) == "" || !strings.Contains(lines[last], "clear filter") {
		last--
	}
	x := ansi.StringWidth(lines[last][:strings.Index(lines[last], "esc clear filter")])
	m.Update(click(x, last))
	assert.Empty(t, p.filter)
	assert.NotContains(t, ansi.Strip(m.View()), "filter:")

	// a severity turns on its tags and the ones above it
	_, err = results(t, m, `{"action":"show","severity":"high","reason":"r"}`)
	require.NoError(t, err)
	openFinding(t, m)
	assert.Equal(t, map[string]bool{tagSev + "critical": true, tagSev + "high": true}, m.details.scan.on)
}

func TestResultsToolShowKeepsTheForm(t *testing.T) {
	m := scanned(t)
	propose(t, m, `{"connector":"ssh","values":{"user_host":"admin@example.com"}}`)
	require.Equal(t, screenForm, m.screen)
	_, err := results(t, m, `{"action":"show","status":"failed","reason":"r"}`)
	require.NoError(t, err)
	assert.Equal(t, screenForm, m.screen, "the form keeps the screen")
	assert.Len(t, findings(m), 1, "the finding waits in the chat")
	assert.Empty(t, m.agent.offers, "no offer in the dock")
}

// TestResultsToolNoSecrets: nothing the results tool returns carries what
// the user typed into a form's secret fields.
func TestResultsToolNoSecrets(t *testing.T) {
	m := scanned(t)
	propose(t, m, `{"connector":"ssh","values":{"user_host":"admin@example.com"}}`)
	for i, f := range m.form.fields {
		if f.Secret {
			m.form.values[i] = "hunter2-secret"
		}
	}
	m.Update(key("esc"))
	var outs []string
	for _, args := range []string{
		`{"action":"summary"}`, `{"action":"list","status":"all","limit":100}`,
		`{"action":"get","check":"protocol"}`, `{"action":"show","status":"failed","reason":"r"}`,
	} {
		out, err := results(t, m, args)
		require.NoError(t, err, args)
		outs = append(outs, out)
	}
	for _, out := range outs {
		assert.NotContains(t, out, "hunter2")
	}
}

// agentSession is an agent model with a session that has answered once.
func agentSession(t *testing.T) (*model, *fakeAgent, tea.Cmd) {
	m, fake := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.Update(key("tab"))
	for _, r := range "hi" {
		m.Update(key(string(r)))
	}
	_, cmd := m.Update(key("enter"))
	waiter := pump(t, m, cmd)
	require.NotNil(t, m.agent.session)
	require.Len(t, fake.prompts, 1)
	return m, fake, waiter
}

// propose calls the scan tool as the agent would and delivers its message.
func propose(t *testing.T, m *model, args string) {
	t.Helper()
	var sent []tea.Msg
	m.agent.host.send = func(msg tea.Msg) { sent = append(sent, msg) }
	for _, tl := range agent.Tools(m.agent.catalog, m.agent.host) {
		if tl.Name == "scan" {
			out, err := tl.Call(t.Context(), []byte(args))
			require.NoError(t, err, out)
		}
	}
	require.Len(t, sent, 1)
	before := m.screen
	m.Update(sent[0])
	require.Equal(t, before, m.screen, "an offer: the agent never takes the screen")
	openOffer(t, m) // the user taps it
}

func TestScanToolOpensModal(t *testing.T) {
	m, fake, waiter := agentSession(t)
	m.startScan = func(command) (*scanRun, error) { return nil, errors.New("not in tests") }
	propose(t, m, `{"connector":"ssh","values":{"user_host":"admin@example.com"},"reason":"check the host"}`)
	require.Equal(t, screenForm, m.screen)
	assert.Equal(t, screenHome, m.formFrom, "the modal opens over the conversation")
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "cnspec scan ssh admin@example.com")
	assert.Contains(t, view, "Proposed: check the host")
	assert.False(t, m.form.dirty(), "a prefilled form has no user edits")

	// the user types the password into the form and taps Scan: the agent
	// hears that the scan started, without the password
	for i, f := range m.form.fields {
		if f.Secret {
			m.form.values[i] = "hunter2"
		}
	}
	x, y := findIn(t, m.View(), "▶ Scan", m.formView.y)
	_, cmd := m.Update(click(x, y))
	require.NotNil(t, cmd)
	msg := cmd()
	require.IsType(t, startScanMsg{}, msg)
	m.Update(msg) // tells the agent, then starts the scan
	require.True(t, m.agent.busy)
	pump(t, m, waiter)
	require.Len(t, fake.prompts, 2)
	assert.Contains(t, fake.prompts[1], "The user started cnspec scan ssh admin@example.com. A message tells you when it is done")
	for _, p := range fake.prompts {
		assert.NotContains(t, p, "hunter2")
	}
}

func TestScanToolCancel(t *testing.T) {
	m, fake, waiter := agentSession(t)
	propose(t, m, `{"connector":"aws","values":{"region":"us-east-1"}}`)
	require.Equal(t, screenForm, m.screen)
	x, y := findIn(t, m.View(), "Cancel", m.formView.y)
	_, cmd := m.Update(click(x, y))
	require.NotNil(t, cmd)
	m.Update(cmd())
	assert.Equal(t, screenHome, m.screen)
	pump(t, m, waiter)
	require.Len(t, fake.prompts, 2)
	assert.Contains(t, fake.prompts[1], "cancelled the aws scan form")
	assert.NotContains(t, ansi.Strip(m.View()), "cnspec told", "notices are for the agent only")
}

func TestCloseCnspec(t *testing.T) {
	ask := func(m *model, reason string) error {
		msgs := make(chan tea.Msg, 1)
		m.agent.host.send = func(msg tea.Msg) { msgs <- msg }
		done := make(chan error, 1)
		go func() { done <- m.agent.host.Close(reason) }()
		m.Update(<-msgs)
		return <-done
	}

	// blocked while the user edits a scan form
	m, _, _ := agentSession(t)
	propose(t, m, `{"connector":"ssh","values":{"user_host":"admin@example.com"}}`)
	m.form.focus(0)
	m.Update(key("x"))
	require.True(t, m.form.dirty())
	err := ask(m, "done")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "editing the ssh scan form")
	assert.False(t, m.closing)

	// otherwise it closes when the turn ends
	m.Update(key("esc"))
	m.agent.busy = true // inside the agent's turn
	require.NoError(t, ask(m, "all done"))
	assert.True(t, m.closing)
	assert.Contains(t, ansi.Strip(m.View()), "the agent closes cnspec: all done")
	_, cmd := m.Update(agentEventMsg{agent.TurnDoneEvent{}, m.agent.session})
	require.NotNil(t, cmd)
	assert.IsType(t, tea.QuitMsg{}, cmd())
}

// A value the agent passes may not start with "-": cnspec would read it
// as a flag.
func TestScanRejectsFlags(t *testing.T) {
	m, _ := cliModel(t)
	_, err := callTool(t, m, "scan", `{"connector":"ssh","values":{"user_host":" -oProxyCommand=x"}}`)
	assert.ErrorContains(t, err, `may not start with "-"`)
	assert.Empty(t, m.agent.offers, "nothing offered")
}

// A finding's card in the chat: its check, severity, title, policy and the
// agent's reason, Details › on its last line; it fits every width.
func TestFindingCard(t *testing.T) {
	m := scanned(t)
	out, err := results(t, m, `{"action":"list","status":"failed","limit":1}`)
	require.NoError(t, err)
	var l struct{ Checks []struct{ ID, Title string } }
	require.NoError(t, json.Unmarshal([]byte(out), &l))
	worst := l.Checks[0]

	// no reason: refused, and nothing is added
	_, err = results(t, m, `{"action":"show","check":"`+worst.ID+`"}`)
	require.ErrorContains(t, err, "give a reason")
	assert.Empty(t, findings(m))

	reason := "Its permissions let any user change it, so anyone on the box can rewrite who belongs to which group."
	_, err = results(t, m, `{"action":"show","check":"`+worst.ID+`","reason":"`+reason+`"}`)
	require.NoError(t, err)
	for _, sz := range append([][2]int{{200, 50}, {140, 45}, {120, 40}, {80, 30}}, phoneSizes...) {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		checkStack(t, "a finding card", m)
		view := ansi.Strip(m.View())
		assert.Contains(t, view, "Finding  ✗ ", "%v", sz)
		assert.Contains(t, view, "Details ›", "%v", sz)
	}
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 50})
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "Finding  ✗ CRITICAL  "+worst.Title)
	assert.Contains(t, view, "Linux Security", "its policy")
	assert.Contains(t, view, "Its permissions let any user change it")

	// Details › opens the check
	m.View()
	var link hit
	for _, h := range m.dock.hits {
		if strings.HasPrefix(h.act, "step:") && h.x1-h.x0 == len("Details ›") {
			link = h
		}
	}
	require.NotZero(t, link.x1, "Details › is a tap target")
	_, cmd := m.Update(click(link.x0, m.dock.y+link.y))
	drive(m, cmd)
	m.View()
	c := m.checkOnScreen()
	require.NotNil(t, c)
	assert.Equal(t, worst.Title, c.Title())
}

// Tools that only read run at the same time, on the real host.
func TestReadsTogether(t *testing.T) {
	m, _ := cliModel(t)
	in := map[string]string{
		"search": `{"searchType":"provider"}`, "findings": `{"action":"history"}`, "policy_details": `{"policy":"x"}`,
		"query_details": `{"check":"x"}`, "guide": `{"topic":"mql"}`, "mql-compiler": `{"mql":"asset.name"}`,
		"mql-schema-resource": `{"resource":"asset"}`, "mql-schema-suggestion": `{"query":"open ports"}`,
	}
	var wg sync.WaitGroup
	for _, tl := range m.agent.registry.Tools() {
		if tl.Effect != agent.Reads {
			continue
		}
		for range 4 {
			wg.Go(func() { _, _ = tl.Call(t.Context(), json.RawMessage(cmp.Or(in[tl.Name], "{}"))) }) // for -race
		}
	}
	m.agent.host.setScanning(true)
	m.agent.host.setScans(nil)
	wg.Wait()
}
