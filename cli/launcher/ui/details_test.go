// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
)

// detailsModel is home after two queries, w by h.
func detailsModel(t *testing.T, w, h int) *model {
	m, _ := shellModel(t)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	for _, q := range []string{"users { name shell }", "packages { name }"} {
		m.agent.input = q
		enter(m)
	}
	m.agent.expanded = true
	return m
}

// paneTap clicks the pane's target act.
func paneTap(t *testing.T, m *model, act string) {
	t.Helper()
	m.View()
	h := hitNamed(t, m.details.hits, act)
	m.Update(click(m.details.x0+h.x0, m.details.y0+h.y))
}

func screenText(m *model) string { return ansi.Strip(m.View()) }

// paneText is the pane alone, as drawn.
func paneText(m *model) string {
	var out []string
	for _, l := range strings.Split(m.View(), "\n") {
		out = append(out, ansi.Strip(ansi.Cut(l, m.details.x0, m.width)))
	}
	return strings.Join(out, "\n")
}

// mqlStep is the nth query's step.
func mqlStep(m *model, n int) int {
	for i, e := range m.agent.entries {
		if e.kind == chatMQL {
			if n == 0 {
				return m.agent.base + i
			}
			n--
		}
	}
	return -1
}

// alt+↑ selects the last step, enter opens it; at 120 columns and more
// the pane sits beside the chat, narrower it covers the screen. The pane
// follows the selection; esc closes it.
func TestDetailsKeys(t *testing.T) {
	for _, size := range [][2]int{{200, 50}, {120, 40}, {49, 45}} {
		m := detailsModel(t, size[0], size[1])
		m.Update(key("alt+up"))
		require.Equal(t, mqlStep(m, 1), m.agent.selected(), "the last query is selected")
		assert.Contains(t, screenText(m), "enter details", "the key help says what enter does")
		m.Update(key("enter"))
		require.NotNil(t, m.details)
		view := screenText(m)
		split := size[0] >= detailsMinWidth
		assert.Equal(t, split, m.paneSplit())
		if split {
			assert.Contains(t, view, "Details")
			assert.Contains(t, view, "×")
			assert.Contains(t, view, "╮╭─ Details", "beside the chat")
			assert.Contains(t, view, "⏺ packages { name }", "the chat stays")
		} else {
			assert.Contains(t, view, "‹ Back  Details")
			assert.NotContains(t, view, "⏺ packages { name }", "the pane covers the chat")
		}
		assert.Contains(t, view, "12 packages · name")
		assert.Contains(t, view, "pkg11", "the whole result")
		assert.Contains(t, view, "Copy MQL")

		// the pane follows the selection
		m.Update(key("alt+up"))
		assert.Equal(t, m.agent.selected(), m.details.entry)
		assert.Contains(t, screenText(m), "root")
		assert.NotContains(t, screenText(m), "pkg11")

		m.Update(key("esc"))
		assert.Nil(t, m.details)
		m.Update(key("esc"))
		assert.Equal(t, -1, m.agent.selected(), "esc unselects")
	}
}

// A tap on Details › opens the pane; ✕ or ‹ Back closes it.
func TestDetailsTap(t *testing.T) {
	for _, size := range [][2]int{{200, 50}, {120, 40}, {49, 45}} {
		m := detailsModel(t, size[0], size[1])
		drive(m, tap(t, m, "step"))
		require.NotNil(t, m.details)
		assert.Contains(t, screenText(m), "root")
		paneTap(t, m, "details-close")
		assert.Nil(t, m.details)
	}
}

// The table sorts and filters; raw shows the JSON; a tree folds.
func TestDetailsViews(t *testing.T) {
	m := detailsModel(t, 200, 50)
	m.openDetails(mqlStep(m, 1))
	m.Update(key("tab")) // the pane takes the keys
	view := paneText(m)
	assert.Regexp(t, `▌name\s*│\n│ pkg00`, view)
	m.Update(key("s"))
	m.Update(key("s"))
	view = paneText(m)
	assert.Contains(t, view, "name ↓")
	assert.Less(t, strings.Index(view, "pkg11"), strings.Index(view, "pkg00"), "sorted down")

	m.Update(key("/"))
	typeText(m, "pkg03")
	m.Update(key("enter"))
	view = paneText(m)
	assert.Contains(t, view, "filter: pkg03")
	assert.NotContains(t, view, "pkg04")
	m.Update(key("esc"))
	assert.NotNil(t, m.details, "the first esc clears the filter")

	m.Update(key("v"))
	assert.Contains(t, paneText(m), `"name": "pkg00"`)

	// a tree folds at a node
	p := m.details
	p.raw = false
	m.agent.entries[p.entry-m.agent.base].q.json = `{"a":{"b":1}}`
	m.agent.entries[p.entry-m.agent.base].q.printed = "x: {\n  a: {\n    b: 1\n  }\n}"
	m.View()
	p.cur = 0
	m.Update(key("enter"))
	view = paneText(m)
	assert.Contains(t, view, "▸ x: { … 3 lines }")
	assert.NotContains(t, view, "b: 1")
}

// Copy MQL, Re-run and Ask about this.
func TestDetailsActions(t *testing.T) {
	m := detailsModel(t, 200, 50)
	var copied string
	m.copyText = func(s string) { copied = s }
	m.openDetails(mqlStep(m, 0))
	paneTap(t, m, "details-copy")
	assert.Equal(t, "users { name shell }", copied)

	n := len(m.agent.entries)
	_, cmd := m.Update(key("r"))
	drive(m, cmd)
	m.View()
	assert.Greater(t, len(m.agent.entries), n, "it ran again")
	assert.Equal(t, m.agent.base+n, m.details.entry, "the pane follows the new run")

	paneTap(t, m, "details-csv")
	require.NotNil(t, m.agent.asking())
	assert.Contains(t, m.agent.asking().title, "CSV file")
	m.Update(key("esc"))

	m.Update(key("a"))
	assert.False(t, m.agent.mql)
	assert.True(t, strings.HasPrefix(m.agent.input, "About `users { name shell }` (1 user · name, shell): "))
	assert.False(t, m.paneFocus, "the input has the keys")
}

// The border between the chat and the pane drags; ctrl+←→ move it.
func TestDetailsSplit(t *testing.T) {
	m := detailsModel(t, 200, 50)
	m.openDetails(mqlStep(m, 0))
	m.View()
	w0 := m.paneWidth(200)
	x := m.details.x0 - 1
	m.Update(click(x, 10))
	require.Equal(t, "details", m.drag)
	m.Update(motion(x-20, 10))
	m.Update(release(x-20, 10))
	assert.Equal(t, w0+20, m.paneWidth(200))
	assert.False(t, m.paneFocus, "opening keeps the focus in the chat")
	m.Update(key("tab"))
	assert.True(t, m.paneFocus, "tab goes to the pane")
	m.Update(key("ctrl+left"))
	assert.Equal(t, w0+22, m.paneWidth(200))
	m.Update(key("tab"))
	assert.False(t, m.paneFocus, "and back")
}

// The exports hold names and values from the target; a spreadsheet must read
// them as text.
func TestCSVExportsEscapeFormulas(t *testing.T) {
	data, err := exportQuery(&queryInfo{json: `[{"name":"=1+1","size":-5}]`, src: "x { name size }"}, "csv")
	require.NoError(t, err)
	assert.Equal(t, "name,size\n'=1+1,-5\n", string(data))

	sp := &scanPane{checks: []agent.CheckData{{Asset: "@web"}}, check: -1, on: map[string]bool{}}
	data, err = sp.checksCSV("")
	require.NoError(t, err)
	assert.Contains(t, string(data), ",'@web,")

	sp.checks[0].Asset = "\x1b=\x1b[2Jweb"
	data, err = sp.checksCSV("")
	require.NoError(t, err)
	assert.Contains(t, string(data), ",'=[2Jweb,", "control characters are dropped before a formula is escaped")
}
