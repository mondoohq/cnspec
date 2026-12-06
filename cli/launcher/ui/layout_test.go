// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

// TestStrictStack renders every screen and state at phone and small sizes.
func TestStrictStack(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	for _, profile := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		withProfile(t, profile)
		for _, sz := range phoneSizes {
			splash := strings.Split(splashView(sz[0], sz[1], "connecting to This computer…"), "\n")
			assert.LessOrEqual(t, len(splash), sz[1], "splash %v", sz)
			for _, l := range splash {
				assert.LessOrEqual(t, ansi.StringWidth(l), sz[0], "splash %v", sz)
			}
			m, _ := agentModel(t)
			m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			check := func(name string) { t.Helper(); checkStack(t, name, m) }
			check("start")
			for _, r := range "kube" {
				m.Update(key(string(r)))
			}
			check("search")
			m.Update(key("esc"))
			m.Update(key("right"))
			check("category")
			for range 6 {
				m.Update(key("right"))
			}
			check("chips scrolled")
			for _, name := range []string{"local", "ssh", "aws", "k8s"} {
				m.Update(openFormMsg{conn: connector(t, name)})
				check("modal " + name)
				m.Update(key("esc"))
			}

			m.Update(key("tab"))
			check("dock focused")
			m.Update(key("ctrl+e"))
			check("dock expanded")
			m.Update(key("esc"))
			m.Update(key("esc"))
			check("dock collapsed")

			fakeShell(t, m)
			m.setTarget(command{conn: connector(t, "local")})
			m.agent.mql = true
			check("MQL mode")
			_, _ = agentQuery(t, m, `{"mql":"command(\"id\").stdout"}`)
			m.agent.expanded, m.dockFocus = true, true
			check("approval, MQL expanded")
			m.Update(key("esc"))
			m.Update(key("esc"))
			m.agent.mql = false

			m.scan = &scanRun{cmd: command{conn: connector(t, "local")}, argv: []string{"scan", "local"}, started: time.Now(),
				lines: []string{strings.Repeat("a long output line ", 10)}}
			m.screen = screenScan
			check("running scan")
			m.done = &scanDoneMsg{}
			check("finished scan")
			m.scan, m.done, m.screen = nil, nil, screenHome

			// the results cover a phone's screen, with ‹ Back first
			m.showResults(coll)
			covered := func(name string) {
				t.Helper()
				framed(t, name, m)
				lines := plainLines(m.View())
				assert.Len(t, lines, sz[1], name)
				assert.Contains(t, lines[0], "‹ Back", "%s %v", name, sz)
			}
			covered("results")
			m.Update(key("up"))
			covered("results, tags")
			m.Update(key("down"))
			m.Update(key("enter"))
			covered("a check")
			m.Update(key("esc"))
			m.Update(key("esc"))
			check("results closed")
			m.Update(openFormMsg{conn: connector(t, "ssh")})
			check("modal over home")
		}
	}
}

// TestSmallHeaderBack: a small screen's header is one line with ‹ Back,
// and a tap on it goes back.
func TestSmallHeaderBack(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 45, Height: 30})
	m.showResults(coll)
	first := plainLines(m.View())[0]
	assert.Contains(t, first, "‹ Back")
	paneTap(t, m, "details-close")
	assert.Nil(t, m.details, "‹ Back closes the results")
}

// TestChipsScroll: the category chips scroll, with ‹ and › to tap.
func TestChipsScroll(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 45, Height: 30})
	m.openPicker()
	view := plainLines(m.View())
	y := -1
	for i, l := range view {
		if strings.Contains(l, "Featured") && strings.Contains(l, "All") {
			y = i
		}
	}
	require.GreaterOrEqual(t, y, 0)
	line := view[y]
	x := ansi.StringWidth(line[:strings.LastIndex(line, "›")])
	m.Update(click(x, y))
	assert.Equal(t, 1, m.start.cat, "› shows the next category") // after Featured
	for range 4 {
		m.Update(click(x, y))
	}
	view = plainLines(m.View())
	require.Contains(t, view[y], "‹")
	xl := ansi.StringWidth(view[y][:strings.Index(view[y], "‹")])
	m.Update(click(xl, y))
	assert.Equal(t, 4, m.start.cat, "‹ shows the previous one")
}

// TestNoFooterWhenShort: below 16 rows the key help is left out, and the
// last line is not taken for it.
func TestNoFooterWhenShort(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 15})
	checkStack(t, "start", m)
	last := plainLines(m.View())[14]
	assert.NotContains(t, last, "ctrl+c")
	assert.Contains(t, last, "╰", "the dock's box is the last line")
}
