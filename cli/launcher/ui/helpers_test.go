// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"go.mondoo.com/cnspec/policy"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/forms"
)

// The helpers the ui tests share: keys, taps and finding text, test
// connectors and models, and checkStack, which checks a screen's layout.

// key is the key named s, as bubbletea names keys ("left", "ctrl+e",
// "shift+tab"); anything else is typed text.
func key(s string) tea.KeyMsg {
	if rest, ok := strings.CutPrefix(s, "alt+"); ok {
		k := key(rest)
		k.Alt = true
		return k
	}
	if t, ok := keyTypes[s]; ok {
		if t == tea.KeySpace {
			return tea.KeyMsg{Type: t, Runes: []rune{' '}}
		}
		return tea.KeyMsg{Type: t}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

var keyTypes = map[string]tea.KeyType{
	"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight,
	"enter": tea.KeyEnter, "esc": tea.KeyEsc, "tab": tea.KeyTab, "shift+tab": tea.KeyShiftTab,
	"backspace": tea.KeyBackspace, " ": tea.KeySpace, "pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown,
	"home": tea.KeyHome, "end": tea.KeyEnd, "ctrl+c": tea.KeyCtrlC, "ctrl+r": tea.KeyCtrlR,
	"ctrl+e": tea.KeyCtrlE, "ctrl+o": tea.KeyCtrlO, "ctrl+t": tea.KeyCtrlT, "ctrl+u": tea.KeyCtrlU,
	"ctrl+d": tea.KeyCtrlD, "ctrl+left": tea.KeyCtrlLeft, "ctrl+right": tea.KeyCtrlRight,
	"ctrl+up": tea.KeyCtrlUp, "ctrl+down": tea.KeyCtrlDown, "delete": tea.KeyDelete,
	"ctrl+a": tea.KeyCtrlA, "ctrl+k": tea.KeyCtrlK, "ctrl+w": tea.KeyCtrlW, "ctrl+j": tea.KeyCtrlJ,
}

func connector(t testing.TB, name string) forms.Connector {
	c, err := forms.Lookup(forms.Catalog(forms.Embedded()), name)
	require.NoError(t, err)
	return c
}

func click(x, y int) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
}

// find returns the cell of the first occurrence of text on the screen.
func find(t *testing.T, view, text string) (int, int) {
	t.Helper()
	for y, line := range strings.Split(ansi.Strip(view), "\n") {
		if i := strings.Index(line, text); i >= 0 {
			return ansi.StringWidth(line[:i]), y
		}
	}
	require.Failf(t, "not on screen", "%q", text)
	return 0, 0
}

func scroll(x, y int, down bool) tea.MouseMsg {
	b := tea.MouseButtonWheelUp
	if down {
		b = tea.MouseButtonWheelDown
	}
	return tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: b}
}

// tap clicks the dock's tap target for act.
func tap(t *testing.T, m *model, act string) tea.Cmd {
	t.Helper()
	m.View()
	h := hitNamed(t, m.dock.hits, act)
	_, cmd := m.Update(click(h.x0, m.dock.y+h.y))
	return cmd
}

// hitNamed is the first target whose act is act, or act with a number.
func hitNamed(t *testing.T, hits []hit, act string) hit {
	t.Helper()
	for _, h := range hits {
		if h.act == act || strings.HasPrefix(h.act, act+":") {
			return h
		}
	}
	require.Failf(t, "no tap target", "%s in %+v", act, hits)
	return hit{}
}

// plainLines are a rendering's lines without styles or trailing blanks.
func plainLines(s string) []string {
	lines := strings.Split(ansi.Strip(s), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	return lines
}

// checkStack renders the screen and checks it is a strict stack: exactly
// h lines no wider than w, the header first, the dock where it says, the
// key help last, each the same as when rendered alone.
func checkStack(t *testing.T, name string, m *model) {
	t.Helper()
	w, h := m.frameSize()
	view := m.View()
	lines := strings.Split(view, "\n")
	require.Len(t, lines, h, "%s %dx%d: exactly the screen's height", name, w, h)
	for i, l := range lines {
		assert.LessOrEqual(t, ansi.StringWidth(l), w, "%s %dx%d line %d: %q", name, w, h, i, ansi.Strip(l))
	}
	got := plainLines(view)
	if m.screen == screenHome && m.details != nil {
		// the details pane: beside the chat under the header, or over it
		framed(t, name, m)
		if m.paneSplit() {
			head, _ := m.homeHeader(w, small(w, h))
			assert.Equal(t, plainLines(strings.Join(fit(head, w, len(head)), "\n")), got[:len(head)], "%s %dx%d: the header", name, w, h)
		} else {
			assert.Contains(t, got[0], "‹ Back", "%s %dx%d: the pane's header first", name, w, h)
		}
		return
	}
	part := func(what string, at int, want []string) {
		t.Helper()
		want = plainLines(strings.Join(fit(want, w, len(want)), "\n"))
		require.LessOrEqual(t, at+len(want), h, "%s %dx%d: %s fits", name, w, h, what)
		assert.Equal(t, want, got[at:at+len(want)], "%s %dx%d: the %s has its own lines", name, w, h, what)
	}

	covered := m.dockShown() && m.agent.expanded && small(w, h) && m.screen != screenHome // the chat fills the screen
	// the header is the first line
	switch {
	case m.screen == screenHome:
		head, _ := m.homeHeader(w, small(w, h))
		part("header", 0, head)
	case m.screen == screenConn && small(w, h):
		assert.Contains(t, got[0], "‹ Back", "%s %dx%d: the menu's header first", name, w, h)
	case covered:
		assert.Contains(t, got[0], "‹ Back", "%s %dx%d: the chat's header first", name, w, h)
	case m.screen == screenPicker:
		part("header", 0, strings.Split(m.chipOver(m.start.layout().header), "\n"))
	case m.screen == screenScan, m.screen == screenConn:
		assert.Contains(t, got[0], "cnspec", "%s %dx%d: the header first", name, w, h)
	}

	// the dock sits on the key help, or on the bottom when it is hidden
	foot := 0
	if footerShown(h) {
		foot = 1
	}
	switch {
	case m.screen == screenHome: // the chat fills the body under the header
		head, _ := m.homeHeader(w, small(w, h))
		dock, _ := m.dockView(w, h-len(head)-foot)
		assert.Equal(t, len(head), m.dock.y, "%s %dx%d: the chat is under the header", name, w, h)
		assert.Len(t, dock, h-len(head)-foot, "%s %dx%d: the chat fills the body", name, w, h)
		part("dock", len(head), dock)
	case m.dockShown() && m.screen != screenForm:
		dock, _ := m.dockView(w, h)
		dock = dock[:min(len(dock), h-foot)]
		assert.Equal(t, h-foot-len(dock), m.dock.y, "%s %dx%d: the dock is on the key help", name, w, h)
		part("dock", h-foot-len(dock), dock)
	}

	// the key help is the last line, or there is none
	if foot == 0 {
		return
	}
	var footer string
	switch {
	case m.screen == screenForm:
		footer = lines[h-1] // the form's keys
		assert.Contains(t, got[h-1], "esc", "%s %dx%d: the form says what esc does", name, w, h)
	case m.dockShown() && (m.dockFocus || (m.agent.expanded && small(w, h))):
		footer = m.dockHelp(w)
	case m.screen == screenPicker:
		m.start.esc = m.escHelp()
		footer = m.start.helpLine(m.start.layout())
	case m.screen == screenScan, m.screen == screenConn, m.screen == screenAgents, m.screen == screenLogin, m.screen == screenOutput:
		footer = lines[h-1]
		assert.Contains(t, got[h-1], "esc", "%s %dx%d: the screen says what esc does", name, w, h)
	}
	part("key help", h-1, []string{footer})
	if small(w, h) {
		assert.LessOrEqual(t, strings.Count(got[h-1], " · "), 2, "%s %dx%d: at most three hints: %q", name, w, h, got[h-1])
	}
}

func withProfile(t *testing.T, p termenv.Profile) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(p)
	t.Cleanup(func() { lipgloss.SetColorProfile(old) })
}

// phoneSizes are phone terminals, portrait and landscape; 49×45 is a
// measured one.
var phoneSizes = [][2]int{{49, 45}, {40, 20}, {45, 30}, {50, 16}, {60, 24}, {90, 20}}

// drive delivers a command's messages until none are left.
func drive(m *model, cmd tea.Cmd) {
	for cmd != nil {
		msg := cmd()
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				drive(m, c)
			}
			return
		}
		if msg == nil {
			return
		}
		_, cmd = m.Update(msg)
	}
}

func dockText(m *model) string {
	lines, _ := m.agent.transcript(200)
	return ansi.Strip(strings.Join(lines, "\n"))
}

func typeText(m *model, s string) {
	for _, r := range s {
		if r == ' ' {
			m.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
			continue
		}
		m.Update(key(string(r)))
	}
}

// run delivers a command's message, as the program would.
func run(m *model, cmd tea.Cmd) {
	if cmd != nil {
		if msg := cmd(); msg != nil {
			m.Update(msg)
		}
	}
}

// tapText taps the first place on screen showing text, from line from on.
func tapText(t *testing.T, m *model, text string, from int) tea.Cmd {
	t.Helper()
	x, y := findIn(t, m.View(), text, from)
	_, cmd := m.Update(click(x, y))
	return cmd
}

// openMenu opens the connection menu with ctrl+k, as the user would.
func openMenu(t *testing.T, m *model) {
	t.Helper()
	_, cmd := m.Update(key("ctrl+k"))
	drive(m, cmd)
	require.Equal(t, screenConn, m.screen)
	m.View()
}

// showResults opens a report's results, as --report does.
func (m *model) showResults(c *policy.ReportCollection) {
	_ = m.openScan(m.keepReport(c, "report.json"))
}

// shownResults is the scan whose results the details pane shows, or 0.
func shownResults(m *model) int {
	if m.screen != screenHome || m.details == nil || m.details.scan == nil {
		return 0
	}
	return m.details.scan.id
}

// endScan delivers the end of a scan, and lets the agent write its summary.
func endScan(t *testing.T, m *model, msg tea.Msg) {
	t.Helper()
	_, cmd := m.Update(msg)
	pumpSession(t, m, cmd)
}
