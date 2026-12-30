// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

// navState names where the user is, for the navigation tests.
func navState(m *model) string {
	a := m.agent
	switch {
	case a.asking() != nil:
		return "permission"
	case m.screen == screenForm:
		return "form"
	case m.screen == screenHome && m.details != nil:
		return "results"
	case m.screen == screenHome && a != nil && a.selected() >= 0:
		return "step"
	case m.screen == screenHome:
		return "home"
	case m.screen == screenConn:
		return "menu"
	case m.screen == screenPicker && m.start.query != "":
		return "search"
	case m.screen == screenPicker:
		return "picker"
	case a != nil && m.dockShown() && a.expanded && (m.dockFocus || small(m.frameSize())):
		return "chat expanded"
	case a != nil && m.dockShown() && m.dockFocus:
		return "chat"
	case m.screen == screenScan && m.done == nil:
		return "scan running"
	case m.screen == screenScan:
		return "scan done"
	}
	return "?"
}

// footerLine is the last line of the screen with text.
func footerLine(view string) (string, int) {
	lines := strings.Split(ansi.Strip(view), "\n")
	y := len(lines) - 1
	for y > 0 && strings.TrimSpace(lines[y]) == "" {
		y--
	}
	return lines[y], y
}

// tapBack goes back by tap: on ‹ Back, the Cancel button, the crumb above
// the current one, or the esc entry of the key help.
func tapBack(t *testing.T, m *model) {
	t.Helper()
	view := ansi.Strip(m.View())
	lines := strings.Split(view, "\n")
	for y, l := range lines {
		if i := strings.Index(l, headerBack); i >= 0 {
			m.Update(click(ansi.StringWidth(l[:i])+1, y))
			return
		}
	}
	if m.screen == screenForm {
		x, y := find(t, view, "Cancel")
		_, cmd := m.Update(click(x+1, y))
		require.NotNil(t, cmd)
		m.Update(cmd()) // the form says it was cancelled
		return
	}
	line, y := footerLine(view)
	i := strings.Index(line, "esc ")
	require.GreaterOrEqual(t, i, 0, "no esc in the key help: %q", line)
	m.Update(click(ansi.StringWidth(line[:i]), y))
}

type navStep struct{ state, esc string }

func TestEscPopsOneLevel(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	plainModel := func(t *testing.T, w, h int) *model {
		m := newModel(forms.Catalog(forms.Embedded()), Options{})
		m.Update(tea.WindowSizeMsg{Width: w, Height: h})
		return m
	}
	running := func(t *testing.T, m *model) {
		m.scan = &scanRun{cmd: command{conn: connector(t, "local")}, argv: []string{"scan", "local"}, started: time.Now()}
		m.screen, m.dockFocus = screenScan, false
	}
	tests := []struct {
		name  string
		size  [2]int
		agent bool
		setup func(t *testing.T, m *model)
		steps []navStep
	}{
		{name: "search", setup: func(t *testing.T, m *model) {
			m.openPicker()
			for _, r := range "ssh" {
				m.Update(key(string(r)))
			}
		}, steps: []navStep{{"search", "clear search"}, {"picker", "back"}}},
		{name: "form over the picker", setup: func(t *testing.T, m *model) {
			m.openPicker()
			m.Update(openFormMsg{conn: connector(t, "local")})
		}, steps: []navStep{{"form", "back"}, {"picker", "back"}}},
		{name: "form over results", setup: func(t *testing.T, m *model) {
			m.showResults(coll)
			m.Update(openFormMsg{conn: connector(t, "ssh")})
		}, steps: []navStep{{"form", "back"}, {"results", "close"}, {"step", "unselect"}}},
		{name: "permission", agent: true, setup: func(t *testing.T, m *model) {
			m.agent.push(permissionAsk(agent.PermissionEvent{Request: acp.RequestPermissionRequest{}, Reply: make(chan acp.PermissionOptionId, 1)}))
			m.dockFocus = true
		}, steps: []navStep{{"permission", "deny"}}},
		{name: "connection menu", setup: func(t *testing.T, m *model) {
			m.openConnMenu()
		}, steps: []navStep{{"menu", "close"}}},
		{name: "picker from the menu", setup: func(t *testing.T, m *model) {
			m.openConnMenu()
			m.connAct("connect", 0)
		}, steps: []navStep{{"picker", "back"}}},
		{name: "running scan", setup: running, steps: []navStep{{"scan running", "back home"}}},
		{name: "finished scan", setup: func(t *testing.T, m *model) {
			running(t, m)
			m.done = &scanDoneMsg{}
			m.scan.id = m.keepReport(coll, "report.json")
		}, steps: []navStep{{"scan done", "back to results"}, {"results", "close"}, {"step", "unselect"}}},
	}
	for _, tc := range tests {
		for _, how := range []string{"esc", "tap"} {
			t.Run(tc.name+" by "+how, func(t *testing.T) {
				w, h := 120, 40
				if tc.size != [2]int{} {
					w, h = tc.size[0], tc.size[1]
				}
				var m *model
				if tc.agent {
					m, _ = agentModel(t)
					m.Update(tea.WindowSizeMsg{Width: w, Height: h})
				} else {
					m = plainModel(t, w, h)
				}
				tc.setup(t, m)
				want := append(tc.steps, navStep{"home", ""})
				var got []navStep
				for range want {
					st := navStep{navState(m), m.back().desc}
					got = append(got, st)
					footer, _ := footerLine(m.View())
					if st.esc != "" {
						want := st.esc
						if small(m.frameSize()) {
							want = shortDesc(want)
						}
						assert.Contains(t, footer, "esc "+want, "the key help says what esc does in %s", st.state)
					} else {
						assert.NotContains(t, footer, "esc ", "nothing to go back to in %s", st.state)
					}
					if st.esc == "" {
						break
					}
					if how == "esc" {
						m.Update(key("esc"))
					} else {
						tapBack(t, m)
					}
				}
				assert.Equal(t, want, got)
				m.Update(key("esc"))
				assert.Equal(t, "home", navState(m), "esc does nothing more")
			})
		}
	}
}

// TestBackToARunningScan: going back leaves a scan running; ctrl+r, or a
// tap on its entry, returns to it, and to its results once it is done.
func TestBackToARunningScan(t *testing.T) {
	m := newModel(forms.Catalog(forms.Embedded()), Options{})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.scan = &scanRun{cmd: command{conn: connector(t, "local")}, argv: []string{"scan", "local"}, started: time.Now()}
	m.screen = screenScan
	m.Update(key("esc"))
	require.Equal(t, screenHome, m.screen)
	footer, y := footerLine(m.View())
	require.Contains(t, footer, "ctrl+r scan running ›")
	m.Update(click(ansi.StringWidth(footer[:strings.Index(footer, "ctrl+r")]), y))
	assert.Equal(t, screenScan, m.screen)
	m.Update(key("esc"))

	// the scan finishes while the user is on the connectors: they stay
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	m.done = &scanDoneMsg{}
	m.scan.id = m.keepReport(coll, "report.json")
	m.shownScan = m.scan.id
	assert.Equal(t, screenHome, m.screen)
	footer, _ = footerLine(m.View())
	assert.Contains(t, footer, "ctrl+r results ›")
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
	assert.Equal(t, m.scan.id, shownResults(m))
}

// In a scan's results esc goes back one level: from a check to the list,
// from the list it closes them; the key help says so, and a tap on it
// does the same.
func TestEscInTheResults(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	for _, w := range []int{120, 45} {
		for _, how := range []string{"esc", "tap"} {
			m := newModel(forms.Catalog(forms.Embedded()), Options{})
			m.Update(tea.WindowSizeMsg{Width: w, Height: 40})
			m.showResults(coll)
			m.Update(key("enter"))
			require.GreaterOrEqual(t, m.details.scan.check, 0)
			for _, want := range []string{"back", "close"} {
				footer, y := footerLine(m.View())
				require.Contains(t, footer, "esc "+want, "%d %s", w, how)
				if how == "esc" {
					m.Update(key("esc"))
				} else {
					m.Update(click(ansi.StringWidth(footer[:strings.Index(footer, "esc ")]), y))
				}
			}
			assert.Nil(t, m.details, "%d %s", w, how)
			assert.Equal(t, screenHome, m.screen)
		}
	}
}
