// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

// Scan again on a finished scan opens its form, filled in, even when
// no form was opened in this session.
func TestScanAgainWithoutForm(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	runningScan(t, m, streamV1)
	m.scan.cmd.values = map[string]string{"sudo": "true"}
	m.Update(scanDoneMsg{run: m.scan})
	require.Nil(t, m.form)
	drive(m, m.scanAgain())
	require.Equal(t, screenForm, m.screen)
	require.NotNil(t, m.form)
	assert.Equal(t, "local", m.form.conn.Name)
	m.View()
}

// A scan never stops without asking: starting another one asks, and
// the running one keeps running until the user agrees.
func TestReplaceScanAsks(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	runningScan(t, m, streamV1)
	run := m.scan
	_, cmd := m.Update(startScanMsg{cmd: command{conn: connector(t, "local")}})
	assert.Nil(t, cmd)
	assert.Same(t, run, m.scan, "still running")
	k := m.agent.asking()
	require.NotNil(t, k)
	assert.True(t, strings.HasPrefix(k.title, "Stop the scan of"), k.title)

	// in a form, the form says it, and a second ▶ Scan replaces it
	m.agent.asks = nil
	m.Update(openFormMsg{conn: connector(t, "local")})
	f := m.form
	_, cmd = m.Update(f.submit()())
	assert.Nil(t, cmd)
	assert.Contains(t, f.err, "Stop the scan of")
	assert.Same(t, run, m.scan)
	msg := f.submit()()
	assert.True(t, msg.(startScanMsg).replace)
}

// Every way to quit asks first when a scan runs; a second ctrl+c
// quits anyway.
func TestQuitGuard(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	assert.NotNil(t, m.quit(), "nothing to lose: quits")
	runningScan(t, m, streamV1)
	m.screen = screenHome // on the scan screen, ctrl+c stops the scan
	for _, quit := range []func() tea.Cmd{
		func() tea.Cmd { m.Update(key("ctrl+c")); _, c := m.Update(key("ctrl+c")); return c },
		func() tea.Cmd { return m.slash("/quit") },
	} {
		m.quitAsked, m.agent.asks = false, nil
		assert.Nil(t, quit())
		require.NotNil(t, m.agent.asking())
		assert.Contains(t, m.agent.asking().title, "the scan of")
	}
	_, cmd := m.Update(key("ctrl+c")) // while it asks, ctrl+c quits
	require.NotNil(t, cmd)
	assert.IsType(t, tea.QuitMsg{}, cmd())
}

// A scan that finishes while the user reads other results leaves them
// alone; its step in the chat opens its own.
func TestFinishedScanKeepsResults(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	runningScan(t, m, streamV1)
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	run := m.scan
	m.showResults(coll)
	reading := shownResults(m)
	require.NotZero(t, reading)
	m.Update(scanDoneMsg{run: run, coll: coll})
	assert.Equal(t, reading, shownResults(m), "the results read are kept")
	require.NotZero(t, run.id)
	m.Update(openScanMsg{run.id})
	assert.Equal(t, run.id, shownResults(m))
	assert.Contains(t, ansi.Strip(m.View()), "This computer › Findings", "its own results")
}

// An ask takes the focus and its keys the key help; a key that answers
// nothing says how to answer, and the focus goes back afterwards.
func TestAskTakesTheFocus(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	overHome(t, m)
	require.False(t, m.dockFocus)
	m.confirm("Sign out?", "Sign out", nil)
	m.Update(nil)
	assert.True(t, m.dockFocus)
	assert.Contains(t, plainLines(m.View())[44], "enter cancel · tab next")
	later()
	m.Update(key("s"))
	assert.Contains(t, ansi.Strip(m.View()), "answer first: enter cancel")
	m.Update(key("esc"))
	assert.Nil(t, m.agent.asking())
	assert.False(t, m.dockFocus, "the focus is back")
}

// Ctrl+c while the agent answers stops the answer, whatever has the
// focus; it does not quit.
func TestCtrlCStopsTheAnswer(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	runLine(m, "hello")
	require.Eventually(t, func() bool { return m.agent.session != nil }, time.Second, time.Millisecond)
	m.agent.busy, m.dockFocus = true, false
	_, cmd := m.Update(key("ctrl+c"))
	assert.Nil(t, cmd, "no quit")
}

// No form offers --ask-pass: there is no terminal to prompt on, and
// the password field takes the password.
func TestNoAskPass(t *testing.T) {
	for _, name := range []string{"ssh", "winrm", "arista"} {
		m := openModal(t, 120, 40, name)
		for _, f := range m.form.fields {
			assert.NotEqual(t, "ask-pass", f.Flag, name)
		}
	}
}

// A question typed while a check is selected is about that check.
func TestQuestionAttachesTheCheck(t *testing.T) {
	m := scanPaneModel(t, 200, 50)
	toPane(m)
	m.Update(key("enter"))
	c := m.details.selectedCheck()
	require.NotNil(t, c)
	m.focusPane(false)
	typeText(m, "why does this fail?")
	m.Update(key("enter"))
	require.NotNil(t, m.agent.finding)
	assert.Equal(t, c.MRN(), m.agent.finding.MRN())
}

// A finished scan shows each asset's score as the number and the
// grade.
func TestScoresAlike(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	scores := reportScores(coll)
	require.NotEmpty(t, scores)
	for _, g := range scores {
		assert.Regexp(t, `^\d+ [A-F]$`, g.text)
	}
}

// In a scan's details, r scans again and a asks; letters the pane
// does not use are not typed anywhere, and with the input focused every
// letter is text.
func TestLetterKeys(t *testing.T) {
	m, _ := agentModel(t)
	fakeScans(t, m)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	scanWith(t, m, "local", nil)
	require.True(t, m.paneKeys())

	m.Update(key("g"))
	assert.True(t, m.details.scan.group, "g groups by policy")
	m.Update(key("q"))
	assert.Equal(t, "", m.agent.input, "the pane's keys never type")

	_, cmd := m.Update(key("r"))
	drive(m, cmd)
	assert.Equal(t, screenForm, m.screen, "r scans again")

	m.Update(key("esc"))
	m.goHome()
	m.focusPane(false)
	for _, l := range []string{"s", "m", "r", "a"} {
		m.Update(key(l))
	}
	assert.Equal(t, "smra", m.agent.input, "the input takes every letter")
}

// In the catalog letters go to its search; home types them into the
// chat.
func TestLettersOnTheStartScreen(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	m.Update(key("s"))
	assert.True(t, m.dockFocus)
	assert.Equal(t, "s", m.agent.input, "home is the chat")
	m.agent.input = ""
	m.openPicker()
	m.Update(key("s"))
	assert.Equal(t, screenPicker, m.screen)
	assert.Equal(t, "s", m.start.query)
}

// Enter on the last field runs ▶ Scan; a form with nothing required
// left empty opens on ▶ Scan.
func TestFormEnter(t *testing.T) {
	m := openModal(t, 140, 45, "local")
	f := m.form
	assert.Equal(t, f.scanButton(), f.cursor, "local needs nothing: it opens on ▶ Scan")

	m = openModal(t, 140, 45, "ssh")
	f = m.form
	assert.Less(t, f.cursor, len(f.fields), "ssh needs a host first")
	m.Update(key("admin@box"))
	var cmd tea.Cmd
	for range len(f.fields) + 1 {
		if _, cmd = m.Update(key("enter")); cmd != nil {
			break
		}
	}
	require.NotNil(t, cmd, "enter through the fields runs ▶ Scan")
	_, ok := cmd().(startScanMsg)
	assert.True(t, ok)
}

// A form opened from + Connect a target… is for connecting: Connect is its
// primary button and what enter on the last field does. Opened to scan
// (/scan, or a form given directly), it scans as before.
func TestFormConnectFirst(t *testing.T) {
	m := newModel(forms.Catalog(forms.Embedded()), Options{})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})

	// + Connect a target… on home opens the catalog to connect
	m.homeAct("connect", 0)
	require.Equal(t, screenPicker, m.screen)
	assert.True(t, m.start.connect)
	m.Update(openEntry(entryNamed(t, m, "local"), m.start.connect)())
	require.Equal(t, screenForm, m.screen)
	f := m.form
	assert.True(t, f.connectFirst)
	assert.Equal(t, f.connectButton(), f.cursor, "local needs nothing: it opens on Connect")
	assert.Contains(t, ansi.Strip(m.View()), "Connect", "and says so in its title")
	_, cmd := m.Update(key("enter"))
	require.NotNil(t, cmd)
	_, ok := cmd().(connectMsg)
	assert.True(t, ok, "enter connects, it does not scan")

	// a target that needs a host: enter through the fields connects
	m = newModel(forms.Catalog(forms.Embedded()), Options{})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	m.homeAct("connect", 0)
	m.Update(openEntry(entryNamed(t, m, "ssh"), m.start.connect)())
	f = m.form
	assert.Less(t, f.cursor, len(f.fields), "ssh needs a host first")
	m.Update(key("admin@box"))
	cmd = nil
	for range len(f.fields) + 1 {
		if _, cmd = m.Update(key("enter")); cmd != nil {
			break
		}
	}
	require.NotNil(t, cmd)
	_, ok = cmd().(connectMsg)
	assert.True(t, ok, "enter through the fields connects")

	// the catalog opened to scan keeps ▶ Scan
	m = newModel(forms.Catalog(forms.Embedded()), Options{})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	m.homeAct("connect", 0)
	m.openPicker()
	assert.False(t, m.start.connect, "opening the catalog again, to scan, forgets the connect")
	m.Update(openEntry(entryNamed(t, m, "local"), m.start.connect)())
	assert.False(t, m.form.connectFirst)
	assert.Equal(t, m.form.scanButton(), m.form.cursor)
}

// entryNamed is the catalog's entry of a connector.
func entryNamed(t *testing.T, m *model, name string) entry {
	t.Helper()
	for _, e := range m.start.entries {
		if e.Name == name {
			return e
		}
	}
	t.Fatalf("no catalog entry %s", name)
	return entry{}
}

// A scan's details have the filters and Export ▾ as buttons, and no other
// actions; a check's start with the crumbs and its MQL with Copy.
func TestResultsButtons(t *testing.T) {
	m, _ := agentModel(t)
	fakeScans(t, m)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	scanWith(t, m, "local", nil)
	m.View()
	acts := map[string]bool{}
	for _, h := range m.details.hits {
		if strings.HasPrefix(h.act, "scan-") && !strings.HasPrefix(h.act, "scan-tag") {
			acts[h.act] = true
		}
	}
	assert.Equal(t, map[string]bool{"scan-crumb:0": true, "scan-menu:policy": true, "scan-menu:state": true,
		"scan-menu:sev": true, "scan-menu:export": true}, acts, "the filters and Export ▾: no other actions")
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "This computer › Findings")
	for _, gone := range []string{"Scan again", "Output ›", "Ask about this ›"} {
		assert.NotContains(t, view, gone)
	}

	m.Update(key("enter"))
	c := m.checkOnScreen()
	require.NotNil(t, c)
	view = ansi.Strip(m.View())
	assert.Contains(t, view, "This computer › Findings › "+c.Title()[:10])
	assert.Contains(t, view, "Copy")
	assert.NotContains(t, view, "Ask about this ›")
	assert.NotContains(t, view, "‹ Back to the list")
	m.Update(key("esc"))

	paneTap(t, m, "scan-menu:export")
	paneTap(t, m, "scan-pick:0") // JSON
	assert.Contains(t, ansi.Strip(m.View()), "Write these results")
}

// A finished scan offers Results › and Scan again as buttons.
func TestScanScreenButtons(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	runningScan(t, m, streamV1)
	m.View()
	require.Len(t, m.scanStop, 1)
	assert.Equal(t, "stop", m.scanStop[0].act)
	m.Update(scanDoneMsg{run: m.scan})
	m.screen = screenScan
	m.View()
	var acts []string
	for _, h := range m.scanStop {
		acts = append(acts, h.act)
	}
	assert.Contains(t, acts, "scan-again")
}

// A phone's key help lists only what a tap can press: no quit,
// no ↑↓, and esc last.
func TestPhoneFooter(t *testing.T) {
	m, _ := agentModel(t)
	fakeScans(t, m)
	m.Update(tea.WindowSizeMsg{Width: 49, Height: 45})
	scanWith(t, m, "local", nil)
	m.dockFocus = false
	help, _ := footerLine(m.View())
	assert.NotContains(t, help, "quit")
	assert.NotContains(t, help, "↑↓")
	assert.Contains(t, help, "a ask")
}
