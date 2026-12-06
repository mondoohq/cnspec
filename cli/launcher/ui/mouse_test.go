// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/cli/reporter"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

func TestStartMouse(t *testing.T) {
	for _, size := range [][2]int{{200, 50}, {100, 30}, {60, 20}} {
		m := newModel(forms.Catalog(forms.Embedded()), Options{})
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m.openPicker()

		// a click selects a card, a second click opens it
		x, y := find(t, m.View(), "AWS account")
		_, cmd := m.Update(click(x+1, y))
		assert.Nil(t, cmd, "%v", size)
		e, _ := m.start.selected()
		require.Equal(t, "aws", e.Name, "%v", size)
		_, cmd = m.Update(click(x+1, y))
		require.NotNil(t, cmd, "%v", size)
		m.Update(cmd())
		require.Equal(t, screenForm, m.screen, "%v", size)
		assert.Equal(t, "aws", m.form.conn.Name)
		m.Update(key("esc"))

		if size[0] < 70 {
			continue // no Browse pane
		}
		// a click on a category shows it
		x, y = find(t, m.View(), "Databases")
		m.Update(click(x, y))
		assert.Equal(t, "Databases", m.start.cats[m.start.cat])
		assert.Equal(t, focusSidebar, m.start.focus)
		// the wheel over the catalog scrolls it; the selection stays
		m.Update(click(x, y)) // back to All, which scrolls
		m.start.cat = slices.Index(m.start.cats, catAll)
		m.start.refresh()
		x, y = findIn(t, m.View(), m.start.entries[m.start.shown[0]].title, 1) // under the chip
		m.Update(scroll(x, y, true))
		assert.Equal(t, 0, m.start.sel)
		assert.Positive(t, m.start.top)
	}
}

func TestResultsMouse(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	m := newModel(nil, Options{})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	m.showResults(coll)
	sp := m.details.scan
	require.Greater(t, len(listed(m)), 1)

	// a tap selects the second check, a second tap opens it
	paneTap(t, m, "details-line:1")
	assert.Equal(t, 1, m.details.cur)
	assert.Equal(t, -1, sp.check)
	paneTap(t, m, "details-line:1")
	require.GreaterOrEqual(t, sp.check, 0)

	// the Findings crumb by tap: back to the list, where it was
	paneTap(t, m, "scan-crumb:1")
	assert.Equal(t, -1, sp.check)
	assert.Equal(t, 1, m.details.cur)

	// the dropdowns by tap
	pickIn(t, m, "policy", tagPolicy+"Mondoo SSH Server Security")
	assert.True(t, sp.on[tagPolicy+"Mondoo SSH Server Security"])
	pickIn(t, m, "state", tagState+"passed")
	assert.True(t, sp.on[tagState+"passed"])
}

func TestFooterTap(t *testing.T) {
	line := fitHelp([]keyHelp{{"↑↓", "move", 9}, {"enter", "open", 9}, {"q", "quit", 9}, {"ctrl+r", "scan", 9}, selectHelp}, 200)
	at := func(label string) int {
		plain := ansi.Strip(line)
		return ansi.StringWidth(plain[:strings.Index(plain, label)])
	}
	k, ok := helpKeyAt(line, at("enter")+2)
	require.True(t, ok)
	assert.Equal(t, "enter", k.String())
	k, ok = helpKeyAt(line, at("quit"))
	require.True(t, ok)
	assert.Equal(t, "q", k.String())
	k, ok = helpKeyAt(line, at("ctrl+r"))
	require.True(t, ok)
	assert.Equal(t, "ctrl+r", k.String())
	_, ok = helpKeyAt(line, at("move"))
	assert.False(t, ok, "↑↓ names no single key")
	_, ok = helpKeyAt(line, at("select text"))
	assert.False(t, ok)

	// a tap on "esc close" in the results' key help closes them
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	m := newModel(forms.Catalog(forms.Embedded()), Options{})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	m.showResults(coll)
	lines := strings.Split(m.View(), "\n")
	y := len(lines) - 1
	for strings.TrimSpace(ansi.Strip(lines[y])) == "" {
		y--
	}
	plain := ansi.Strip(lines[y])
	require.Contains(t, plain, "esc close")
	x := ansi.StringWidth(plain[:strings.Index(plain, "esc close")])
	m.Update(click(x, y))
	assert.Nil(t, m.details)
}

// TestMouseOnly goes through a session with taps and typed text only: from
// home, open the catalog and a connector, fill it in, scan, open a check,
// ask the agent about it, expand and collapse the chat, and go back home.
// On a desktop terminal and on a phone.
func TestMouseOnly(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	report := filepath.Join(t.TempDir(), "report.json")
	f, err := os.Create(report)
	require.NoError(t, err)
	require.NoError(t, reporter.WriteCollection(coll, f))
	require.NoError(t, f.Close())

	for _, size := range [][2]int{{140, 45}, {45, 30}} {
		m, fake := agentModel(t)
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		var scanned []string
		m.startScan = func(c command) (*scanRun, error) {
			scanned = c.argv()
			return &scanRun{cmd: c, argv: c.argv(), started: time.Now(), msgs: make(chan tea.Msg, 1), cancel: func() {}, dir: t.TempDir()}, nil
		}

		// home's "+ Connect a target…" opens the catalog
		require.Equal(t, screenHome, m.screen)
		tap(t, m, "connect")
		require.Equal(t, screenPicker, m.screen, "%v", size)

		// open a connector: tap its entry, then tap it again
		tapText(t, m, "This computer", 1) // under the chip
		run(m, tapText(t, m, "This computer", 1))
		require.Equal(t, screenForm, m.screen, "%v", size)

		// fill it in: tap the sudo toggle, then Scan
		x, y := findIn(t, m.View(), "sudo", m.formView.y)
		m.Update(click(x, y))
		val := m.formView.value[y-m.formView.y]
		if val[1] == 0 {
			y++
			val = m.formView.value[y-m.formView.y]
		}
		m.Update(click(m.formView.x+val[0], y))
		cmd := tapText(t, m, "▶ Scan", m.formView.y)
		require.NotNil(t, cmd)
		_, cmd = m.Update(cmd()) // startScanMsg
		run(m, cmd)
		toProgress(t, m)
		assert.Equal(t, []string{"scan", "local", "--sudo=true"}, scanned)
		endScan(t, m, doneWith(t, report))
		require.NotZero(t, shownResults(m), "%v: the results open", size)

		// open a check: a tap selects its row, a second opens it
		paneTap(t, m, "details-line:0")
		paneTap(t, m, "details-line:0")
		require.NotNil(t, m.checkOnScreen(), "%v", size)

		// ask the agent: beside the pane tap the prompt, type, tap Send; on
		// a phone, where the pane covers the chat, its Ask about this ›
		if m.paneSplit() {
			tap(t, m, "send") // focuses the dock; nothing typed yet
			require.True(t, m.dockFocus)
			for _, ch := range "why does this fail?" {
				m.Update(key(string(ch)))
			}
			pumpSession(t, m, tap(t, m, "send"))
		} else {
			_, cmd := m.Update(key("a")) // ask about the check
			pumpSession(t, m, cmd)
		}
		// the scan's summary was a turn of its own; the question is the next
		require.Len(t, fake.prompts, 2, "%v", size)
		assert.Contains(t, fake.prompts[0], "[cnspec] The scan of This computer finished")
		assert.NotContains(t, fake.prompts[0], "why does this fail?")
		assert.NotContains(t, fake.prompts[1], "[cnspec] The scan")
		assert.True(t, m.agent.expanded)
		checkStack(t, "chat", m)

		// back home by tap, where the conversation goes on
		if m.details != nil {
			paneTap(t, m, "details-close") // × closes the pane
		}
		for i := 0; i < 5 && m.screen != screenHome; i++ {
			m.dockFocus = false
			tapBack(t, m)
		}
		require.Equal(t, screenHome, m.screen, "%v", size)
		assert.True(t, m.dockFocus)
		assert.Contains(t, ansi.Strip(m.View()), "about: ", "%v: the question, about the check", size)
		checkStack(t, "home", m)
	}
}

// While the agent writes a scan's summary, asking about a check waits:
// the question never runs beside the summary's turn, nor joins it.
func TestAskWhileSummaryRuns(t *testing.T) {
	m, fake := agentModel(t)
	fakeScans(t, m)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	m.Update(openFormMsg{conn: connector(t, "local")})
	cmd, err := m.form.command()
	require.NoError(t, err)
	_, next := m.Update(startScanMsg{cmd: cmd})
	m.Update(next())
	_, summary := m.Update(doneWith(t, writeReport(t, m))) // its turn starts; not pumped yet
	require.True(t, m.agent.busy, "the summary's turn runs")
	open := m.homeAct("open-scan", m.scans[len(m.scans)-1].ID)
	m.Update(open())
	toPane(m)
	m.Update(key("enter"))
	require.NotNil(t, m.checkOnScreen())

	m.Update(key("a"))
	assert.Contains(t, m.flash, "still answering")
	assert.True(t, m.paneKeys(), "the check stays open, with the keys")
	for _, e := range m.agent.entries {
		assert.NotEqual(t, chatUser, e.kind, "no question while the summary runs")
	}
	pumpSession(t, m, summary)
	require.False(t, m.agent.busy)
	_, ask := m.Update(key("a")) // now it goes, as a turn of its own
	pumpSession(t, m, ask)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	require.Len(t, fake.prompts, 2)
	assert.Contains(t, fake.prompts[0], "[cnspec] The scan of")
	assert.NotContains(t, fake.prompts[1], "[cnspec] The scan of")
}
