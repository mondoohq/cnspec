// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

// Every screen has home's one header line: the badge and crumbs, the
// chip on the right; no version, status or working directory anywhere.
func TestSharedHeader(t *testing.T) {
	for _, sz := range [][2]int{{200, 50}, {140, 45}, {49, 45}} {
		m, _ := agentModel(t)
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		fakeScans(t, m)
		screens := map[string]func(){
			"picker":  func() { m.openPicker() },
			"results": func() { scanWith(t, m, "local", nil) },
			"agents":  func() { drive(m, m.openAgents()) },
			"form":    func() { m.Update(openFormMsg{conn: connector(t, "ssh")}) },
		}
		for name, open := range screens {
			m.goHome()
			open()
			view := ansi.Strip(m.View())
			top := strings.Split(view, "\n")[0]
			if m.paneShown() && !m.paneSplit() {
				// the results cover a phone's screen, with ‹ Back
				assert.True(t, strings.HasPrefix(top, "‹ Back"), "%s %v: %q", name, sz, top)
				checkStack(t, name, m)
				m.closeDetails()
				continue
			}
			assert.True(t, strings.HasPrefix(top, " cnspec "), "%s %v: %q", name, sz, top)
			assert.Contains(t, top, "▾", "%s %v: the chip", name, sz)
			assert.NotContains(t, view, "unstable", "%s %v", name, sz)
			assert.NotContains(t, view, "cnspec v", "%s %v", name, sz)
			assert.NotContains(t, view, "~/", "%s %v: no working directory", name, sz)
			checkStack(t, name, m)

			// a tap on the chip opens the menu, on every screen
			x := ansi.StringWidth(top) - 3
			m.Update(click(x, 0))
			assert.Equal(t, screenConn, m.screen, "%s %v", name, sz)
			m.closeConnMenu()
		}
	}
}

// The picker: crumbs, then Browse and the catalog at once; the count in
// the catalog's title; the logo under the categories only where it fits.
func TestPickerHeader(t *testing.T) {
	for _, sz := range [][2]int{{200, 50}, {140, 45}, {49, 45}} {
		m, _ := agentModel(t)
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		m.openPicker()
		lines := strings.Split(ansi.Strip(m.View()), "\n")
		if sz[0] >= 140 {
			assert.Contains(t, lines[0], "Home › Connect › Featured")
			assert.True(t, strings.HasPrefix(lines[1], "╭─ Browse"), "%v: %q", sz, lines[1])
			assert.Regexp(t, `Featured · \d+ of \d+`, lines[1])
		}
		logo := strings.Contains(strings.Join(lines, "\n"), strings.Split(cnspec.Logo, "\n")[1])
		assert.Equal(t, sz[0] >= 140, logo, "%v: the logo where it fits", sz)
		checkStack(t, "picker", m)
	}
}

// The target menu says the state, cnspec's version, the sign-in and the
// agent; on a phone too.
func TestMenuStatus(t *testing.T) {
	for _, sz := range [][2]int{{140, 45}, {49, 45}} {
		m, _ := agentModel(t)
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		fakeShell(t, m)
		connectWith(t, m, "local", nil)
		openMenu(t, m)
		view := ansi.Strip(m.View())
		for _, want := range []string{"status   ● Connected to", "cnspec   " + version(), "sign-in  ", "agent    via fake"} {
			assert.Contains(t, view, want, "%v", sz)
		}
		require.Equal(t, screenConn, m.screen)
	}
}

// The chip opens the target menu with the details pane open beside the
// chat, focused or not.
func TestChipWithPaneOpen(t *testing.T) {
	for _, w := range []int{200, 120} {
		for _, focused := range []bool{false, true} {
			m := detailsModel(t, w, 45)
			m.openDetails(mqlStep(m, 0))
			if focused {
				m.Update(key("tab"))
			}
			m.View()
			require.True(t, m.paneSplit())
			require.GreaterOrEqual(t, m.chip.y, 0)
			m.Update(click(m.chip.x1-2, m.chip.y))
			assert.Equal(t, screenConn, m.screen, "%d, pane focused %v", w, focused)
		}
	}
}

// The header's taps come first: on every screen and in every state that
// draws the chip, a tap on it opens the target menu, whatever lies open
// below it.
func TestHeaderTapsFirst(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	states := []struct {
		name string
		set  func(m *model)
	}{
		{"home", func(*model) {}},
		{"pane open", func(m *model) { m.openDetails(mqlStep(m, 0)) }},
		{"pane focused", func(m *model) { m.openDetails(mqlStep(m, 0)); m.Update(key("tab")) }},
		{"slash menu", func(m *model) { m.agent.setInput([]rune("/"), 1) }},
		{"dock expanded", func(m *model) { m.agent.expanded = true }},
		{"picker", func(m *model) { m.openPicker() }},
		{"form", func(m *model) { m.openPicker(); m.Update(openFormMsg{conn: connector(t, "ssh")}) }},
		{"results", func(m *model) { m.showResults(coll) }},
		{"results, dock focused", func(m *model) { m.showResults(coll); m.Update(key("tab")) }},
	}
	for _, w := range []int{49, 120, 200} {
		for _, st := range states {
			m := detailsModel(t, w, 45)
			st.set(m)
			m.View()
			if m.chip.y < 0 {
				continue // nothing shows the chip: a pane over the screen
			}
			m.Update(click(m.chip.x0+(m.chip.x1-m.chip.x0)/2, m.chip.y))
			assert.Equal(t, screenConn, m.screen, "%s at %d", st.name, w)
		}
	}
}
