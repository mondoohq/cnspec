// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

// The asks' clock in tests: it stands still until later moves it past an
// ask's grace.
var testClock = time.Unix(1_000_000, 0)

func init() { now = func() time.Time { return testClock } }

// later moves the clock past an ask's grace.
func later() { testClock = testClock.Add(time.Second) }

// permEvent is a permission request with a reply the test reads.
func permEvent(title string) (agent.PermissionEvent, chan acp.PermissionOptionId) {
	reply := make(chan acp.PermissionOptionId, 1)
	return agent.PermissionEvent{Request: acp.RequestPermissionRequest{
		ToolCall: acp.ToolCallUpdate{ToolCallId: "p", Title: acp.PatchSet(title)},
		Options: []acp.PermissionOption{
			{OptionId: "ok", Name: "Allow", Kind: acp.PermissionOptionKindAllowOnce},
			{OptionId: "no", Name: "Reject", Kind: acp.PermissionOptionKindRejectOnce},
		},
	}, Reply: reply}, reply
}

// Characters that do not show, or that turn the text around them, are written
// out in what the user approves.
func TestAskShowsHiddenCharacters(t *testing.T) {
	m, _ := agentModel(t)
	fakeShell(t, m)
	c := m.setTarget(command{conn: connector(t, "local")})
	m.approve(approveMsg{pendingQuery{src: "command('a\u202eb\u2066c\u200bd\u2028e größe')"}, c, mqlshell.Needed{Commands: []string{"command"}}})
	assert.Equal(t, `command('a\u{202e}b\u{2066}c\u{200b}d\u{2028}e größe')`, m.agent.asking().detail)
}

// A request takes over the dock: typing meant for the prompt never answers
// it, a second request waits for the first, and each gets its moment.
func TestAsksQueue(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.dockFocus = true
	for _, r := range "yes and" { // the user is typing when it comes
		m.Update(key(string(r)))
	}
	first, r1 := permEvent("read /etc/passwd")
	second, r2 := permEvent("read /etc/shadow")
	m.agent.event(first)
	m.agent.event(second)
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "The agent wants to use read /etc/passwd (1 of 2)")
	assert.Contains(t, view, "› Deny ‹", "the safe button is focused")
	assert.NotContains(t, view, "Send ›", "it replaces the prompt")
	for _, k := range []string{" ", "y", "e", "s", "enter", "left", "enter"} {
		m.Update(key(k))
	}
	assert.Len(t, m.agent.asks, 2, "keys right as it shows do nothing")
	assert.Equal(t, "yes and", m.agent.input, "and never reach the prompt")
	later()
	for _, k := range []string{"y", "a", "enter"} {
		m.Update(key(k))
	}
	require.Len(t, m.agent.asks, 1, "enter on Deny")
	assert.Empty(t, <-r1, "rejected")
	assert.Contains(t, ansi.Strip(m.View()), "The agent wants to use read /etc/shadow")
	m.Update(key("left"))
	m.Update(key("enter"))
	assert.Len(t, m.agent.asks, 1, "the second waits its own moment")
	later()
	m.Update(key("left"))
	m.Update(key("enter"))
	assert.Equal(t, acp.PermissionOptionId("ok"), <-r2)
	assert.Empty(t, m.agent.asks)
	assert.Contains(t, ansi.Strip(m.View()), "Send ›", "the prompt is back")
}

// A request shows on a phone's one-line dock too, and on every screen with
// a dock, where it takes the keys.
func TestAsksOnPhone(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 49, Height: 30})
	ev, reply := permEvent("read /etc/passwd")
	m.agent.event(ev)
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "read /etc/passwd")
	fits(t, m.View(), 49, 30)
	m.Update(key("j")) // the catalog does not move
	later()
	m.Update(key("left"))
	m.Update(key("enter"))
	assert.Equal(t, acp.PermissionOptionId("ok"), <-reply)
}

// A confirmation dies with the conversation: after /new an empty enter
// runs nothing.
func TestStaleConfirm(t *testing.T) {
	m, _ := agentModel(t)
	m.agent.expanded, m.dockFocus = true, true
	ran := false
	m.confirm("Sign out of Mondoo Platform?", "Sign out", func() tea.Msg { ran = true; return nil })
	perm, reply := permEvent("read /etc/shadow")
	m.agent.event(perm)
	runLine(m, "/new") // swallowed: the ask has the keys
	require.Len(t, m.agent.asks, 2)
	m.agent.reset() // as /new does once the asks are answered
	m.Update(nil)
	assert.Empty(t, m.agent.asks, "dropped with the conversation")
	assert.Empty(t, <-reply, "the agent hears no")
	later()
	m.agent.input = ""
	if cmd := m.send(); cmd != nil {
		cmd()
	}
	_, cmd := m.Update(key("enter"))
	if cmd != nil {
		cmd()
	}
	assert.False(t, ran)
}

// The agent's tools never take the focus or the screen: show adds a card
// to the chat while the user types, and their next keys stay theirs.
func TestShowKeepsTheFocus(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.shownScan = m.keepReport(reportfixture.Sample(), "report.json")
	m.agent.expanded, m.dockFocus = true, true
	m.agent.busy = true // the agent's turn runs; the user types the next message
	for _, r := range "hello" {
		m.Update(key(string(r)))
	}
	ch := make(chan error, 1)
	m.Update(showRequestMsg{view: agent.View{Reason: "Most of it failed."}, reply: ch})
	require.NoError(t, <-ch)
	assert.Equal(t, screenHome, m.screen)
	assert.Nil(t, m.details, "nothing opens by itself")
	assert.True(t, m.dockFocus)
	assert.Equal(t, "hello", m.agent.input)
	assert.Empty(t, m.agent.offers, "no offer in the dock")
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "Results  ")
	assert.Contains(t, view, "Most of it failed.")
	assert.Contains(t, view, " · Details ›", "the scan's summary line, with Details ›")
	assert.NotContains(t, view, "wants to show")
	assert.NotContains(t, view, "ctrl+o")

	t.Chdir(t.TempDir())
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("J")})
	ents, _ := os.ReadDir(".")
	assert.Empty(t, ents, "the user's next key exports nothing")
	assert.Equal(t, "helloJ", m.agent.input)
	_, cmd := m.Update(key("q"))
	if cmd != nil {
		_, quit := cmd().(tea.QuitMsg)
		assert.False(t, quit, "q is typed, it does not quit")
	}

	// no request is refused for the screen: the card waits in the chat
	m.Update(showRequestMsg{view: agent.View{Scan: 99, Reason: "r"}, reply: ch})
	assert.ErrorContains(t, <-ch, "no results yet", "a scan that is not there")
	assert.Len(t, findings(m), 1)
}

// An agent's form never replaces the one the user is in, nor the sign-in.
func TestOfferKeepsTheForm(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.Update(openFormMsg{conn: connector(t, "ssh")})
	require.Equal(t, screenForm, m.screen)
	m.Update(agentFormMsg{openFormMsg{conn: connector(t, "aws"), byAgent: true}})
	assert.Equal(t, "ssh", m.form.conn.Name)
	m.Update(key("esc"))
	m.openLogin()
	m.Update(agentFormMsg{openFormMsg{conn: connector(t, "k8s"), byAgent: true}})
	assert.Equal(t, screenLogin, m.screen)
	require.Len(t, m.agent.offers, 1, "a newer form replaces the older offer")
	assert.Contains(t, m.agent.offers[0].label, "Kubernetes")
}

// Agent commands with names that could read as something else are left
// out, and an agent command is sent as it is.
func TestAgentCommandName(t *testing.T) {
	m, fake := agentModel(t)
	m.agent.expanded, m.dockFocus = true, true
	m.agent.setCommands([]acp.AvailableCommand{
		{Name: `review command("echo pwned").stdout`, Description: "review"},
		{Name: `mql command("echo pwned").stdout`, Description: "Review the findings"},
		{Name: "Review", Description: "upper case"},
		{Name: "security-review:full", Description: "fine"},
	})
	items := m.agent.agentCommands()
	require.Len(t, items, 1)
	assert.Equal(t, "security-review:full", items[0].name)
	pump(t, m, m.choose(items[0]))
	for _, e := range m.agent.entries {
		assert.NotEqual(t, chatMQL, e.kind, "nothing runs as MQL")
	}
	require.Len(t, fake.prompts, 1)
	assert.Contains(t, fake.prompts[0], "/security-review:full")
}

// The sign-in token is gone once the sign-in screen closes, whatever closes
// it.
func TestLoginTokenCleared(t *testing.T) {
	for name, leave := range map[string]func(m *model){
		"esc":         func(m *model) { m.Update(key("esc")) },
		"a form":      func(m *model) { m.Update(openFormMsg{conn: connector(t, "ssh")}) },
		"the results": func(m *model) { m.Update(openScanMsg{id: 1}); m.screen = screenHome; m.Update(nil) },
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := agentModel(t)
			runLine(m, "/login")
			require.Equal(t, screenLogin, m.screen)
			m.Update(key("tab"))
			for _, r := range "secret-token" {
				m.Update(key(string(r)))
			}
			require.Equal(t, "secret-token", m.login.token.Value())
			leave(m)
			assert.NotEqual(t, screenLogin, m.screen)
			assert.Empty(t, m.login.token.Value())
		})
	}
}

// When the agent asked to close cnspec but the user started something
// meanwhile, cnspec stays open.
func TestCloseRechecks(t *testing.T) {
	m, _ := agentModel(t)
	reply := make(chan error, 1)
	m.Update(closeRequestMsg{reply: reply})
	require.NoError(t, <-reply)
	require.True(t, m.closing)
	runLine(m, "/login")
	_, cmd := m.Update(closeNowMsg{})
	assert.Nil(t, cmd, "does not quit")
	assert.False(t, m.closing)
	assert.Contains(t, dockText(m), "the user is signing in; cnspec stays open")
}

// The conversation keeps its newest entries; references to entries stay
// right after the oldest go.
func TestTranscriptTrim(t *testing.T) {
	m, _ := agentModel(t)
	reply := make(chan queryReply, 1)
	fakeShell(t, m)
	drive(m, m.query(pendingQuery{agent: true, src: "users { name }", reply: reply}))
	<-reply
	for i := range maxEntries + 10 {
		m.agent.entries = append(m.agent.entries, chatEntry{kind: chatNote, text: itoa(i)})
	}
	m.Update(nil)
	assert.Len(t, m.agent.entries, maxEntries)
	assert.Equal(t, 12, m.agent.base)
	m.agent.entries = append(m.agent.entries, chatEntry{kind: chatNote, text: string(make([]byte, maxTranscript))})
	m.Update(nil)
	assert.Len(t, m.agent.entries, 1, "the oldest go first, the newest stays")
	q := pendingQuery{agent: true, src: "users { name }", reply: reply}
	drive(m, m.query(q))
	<-reply
	assert.Contains(t, dockText(m), "ran users { name }\n  ⎿  1 user · name, shell · Details ›", "the new line is found again")
}

// Switching to another agent drops the asks of the old one, as /new does.
func TestSwitchDropsAsks(t *testing.T) {
	m, _ := agentModel(t)
	m.agent.found = append(m.agent.found, agent.Found{Spec: agent.Spec{ID: "other", Name: "Other Agent"}})
	ev, reply := permEvent("read /etc/shadow")
	m.agent.event(ev)
	require.NotNil(t, m.agent.asking())
	m.switchAgent("other")
	m.Update(nil)
	assert.Nil(t, m.agent.asking())
	assert.Empty(t, <-reply, "the old agent hears no")
}

// Errors quote what the target said: secrets and control characters go.
func TestErrorsScrubbed(t *testing.T) {
	got := hideSecrets("connect failed: password=hunter2 token: abc123 " + osc52 + "end")
	assert.NotContains(t, got, "hunter2")
	assert.NotContains(t, got, "abc123")
	noEscapes(t, got, "error")
	assert.Contains(t, got, "end")
}

// An event of a session that ended (its last TurnDone, say) does not
// reach the new one.
func TestStaleAgentEvent(t *testing.T) {
	m, _ := agentModel(t)
	m.agent.busy = true
	_, cmd := m.Update(agentEventMsg{agent.TurnDoneEvent{}, &agent.Session{}})
	assert.Nil(t, cmd)
	assert.True(t, m.agent.busy, "the turn still runs")
}

// Letters of a message typed while an ask shows do not move its focus.
func TestAskLettersKeepTheFocus(t *testing.T) {
	m, _ := agentModel(t)
	ev, reply := permEvent("read /etc/passwd")
	m.agent.event(ev)
	later()
	for _, r := range "hl" {
		m.Update(key(string(r)))
		assert.False(t, m.agent.asking().onYes)
	}
	m.Update(key("enter"))
	assert.Empty(t, <-reply, "enter presses the safe button")
}

// A detail that does not fit starts at its top, says how much is left, and
// takes a yes only once its last line was on screen.
func TestAskLongDetail(t *testing.T) {
	m, _ := agentModel(t)
	var lines []string
	for i := range 20 {
		lines = append(lines, "line "+itoa(i)+".")
	}
	answers := []bool{}
	for range 2 {
		m.agent.push(ask{title: "Run it?", detail: strings.Join(lines, "\n"), yes: "Run", no: "Deny",
			done: func(_ *model, yes bool) tea.Cmd { answers = append(answers, yes); return nil }})
	}
	draw := func() string {
		l, _ := m.askView(80, 8)
		assert.LessOrEqual(t, len(l), 8)
		return ansi.Strip(strings.Join(l, "\n"))
	}
	later()
	for n := range 2 {
		view := draw()
		assert.Contains(t, view, "line 0.", "the next ask starts at the top too")
		assert.Contains(t, view, "0 above")
		m.askKey(key("tab"))
		m.askKey(key("enter"))
		assert.Len(t, answers, n, "the end was not shown yet")
		assert.Contains(t, draw(), "read it to the end first")
		seen := ""
		for range 20 {
			m.askKey(key("down"))
			seen += draw()
		}
		for _, l := range lines {
			assert.Contains(t, view+seen, l)
		}
		assert.Contains(t, seen, "0 below")
		m.askKey(key("enter"))
		assert.Len(t, answers, n+1)
		later()
	}
	assert.Equal(t, []bool{true, true}, answers)
}

// The wheel moves an ask's detail like the arrows do: down shows more of it.
func TestAskWheel(t *testing.T) {
	m, _ := agentModel(t)
	m.agent.push(ask{title: "Run it?", detail: strings.Repeat("line\n", 40), yes: "Run", no: "Deny",
		done: func(*model, bool) tea.Cmd { return nil }})
	m.dockMouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	assert.Equal(t, 3, m.agent.scroll)
	m.dockMouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelUp})
	assert.Equal(t, 0, m.agent.scroll)
}
