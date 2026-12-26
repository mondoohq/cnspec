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
	"go.mondoo.com/cnspec/cli/launcher/forms"
)

// findLast is find for the last occurrence on the screen: the modal draws
// over the catalog, which may show the same text above it.
func findIn(t *testing.T, view, text string, from int) (int, int) {
	t.Helper()
	for y, line := range strings.Split(ansi.Strip(view), "\n") {
		if y < from {
			continue
		}
		if i := strings.Index(line, text); i >= 0 {
			return ansi.StringWidth(line[:i]), y
		}
	}
	require.Failf(t, "not on screen", "%q", text)
	return 0, 0
}

func openModal(t *testing.T, w, h int, name string) *model {
	m := newModel(forms.Catalog(forms.Embedded()), Options{})
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	m.Update(openFormMsg{conn: connector(t, name)})
	require.Equal(t, screenForm, m.screen)
	m.View()
	return m
}

func TestModalTaps(t *testing.T) {
	for _, size := range [][2]int{{200, 50}, {45, 30}} {
		m := openModal(t, size[0], size[1], "ssh")
		f := m.form
		top := m.formView.y

		// a tap on a field focuses it, a tap on its toggle flips it
		x, y := findIn(t, m.View(), "sudo", top)
		m.Update(click(x, y))
		require.Equal(t, "sudo", f.fields[f.cursor].Label, "%v", size)
		val := m.formView.value[y-m.formView.y]
		if val[1] == 0 { // stacked: the value is on the next line
			y++
			val = m.formView.value[y-m.formView.y]
		}
		require.NotZero(t, val[1], "%v", size)
		m.Update(click(m.formView.x+val[0], y))
		assert.Equal(t, "true", f.values[f.cursor], "%v", size)
		m.Update(click(m.formView.x+val[0], y))
		assert.Equal(t, "false", f.values[f.cursor], "%v", size)

		// the wheel scrolls the form; the focus stays
		before := f.cursor
		m.Update(scroll(m.formView.x+2, m.formView.y+2, false))
		assert.Equal(t, before, f.cursor, "%v", size)
		assert.True(t, f.scrolled, "%v", size)

		// Scan without the required target says why; Cancel closes
		m.View()
		x, y = findIn(t, m.View(), "▶ Scan", top)
		_, cmd := m.Update(click(x, y))
		assert.Nil(t, cmd)
		assert.Contains(t, f.err, "required", "%v", size)
		m.View()
		x, y = findIn(t, m.View(), "Cancel", top)
		_, cmd = m.Update(click(x, y))
		require.NotNil(t, cmd)
		m.Update(cmd())
		assert.Equal(t, screenHome, m.screen, "%v", size)
	}
}

func TestModalOptions(t *testing.T) {
	m := openModal(t, 200, 50, "aws")
	f := m.form
	i := 0
	for ; f.fields[i].Label != "discover"; i++ {
	}
	require.NotEmpty(t, f.options[i])
	x, y := findIn(t, m.View(), "discover", m.formView.y)
	m.Update(click(x, y))
	require.Equal(t, i, f.cursor)
	_, y = findIn(t, m.View(), "discover", m.formView.y) // the form scrolls to it
	val := m.formView.value[y-m.formView.y]
	// a text field with suggestions: a tap on its hint shows the next
	assert.NotContains(t, ansi.Strip(m.View()), "◂ ")
	m.Update(click(m.formView.x+val[1]-1, y))
	assert.Equal(t, f.options[i][0], f.values[i])
	m.View()
	val = m.formView.value[y-m.formView.y]
	m.Update(click(m.formView.x+val[1]-1, y))
	assert.Equal(t, f.options[i][1], f.values[i])
}

// A command an agent proposes shows whole, and runs only once all of it was
// on screen.
func TestModalShowsTheWholeCommand(t *testing.T) {
	long := "server --stdio " + strings.Repeat("--option value ", 40) + "--last end"
	open := func(w, h int, byAgent bool) *model {
		m := newModel(forms.Catalog(forms.Embedded()), Options{})
		m.Update(tea.WindowSizeMsg{Width: w, Height: h})
		m.Update(openFormMsg{conn: connector(t, "mcp"), values: map[string]string{"transport": "stdio", "server": long},
			connect: true, byAgent: byAgent})
		m.View()
		return m
	}
	for _, size := range [][2]int{{120, 40}, {45, 45}} {
		m := open(size[0], size[1], true)
		var all string
		for _, l := range m.formView.lines {
			all += strings.Trim(ansi.Strip(l), " │")
		}
		assert.Contains(t, strings.ReplaceAll(all, " ", ""), strings.ReplaceAll(long, " ", ""), "%v", size)
		_, cmd := m.Update(key("enter"))
		assert.NotNil(t, cmd, "%v", size)
	}

	m := open(100, 20, true)
	for _, k := range []string{"enter", "ctrl+t", "ctrl+r"} {
		_, cmd := m.Update(key(k))
		assert.Nil(t, cmd, k)
		assert.Contains(t, ansi.Strip(m.View()), "read the command to its end first", k)
	}
	seen := ansi.Strip(m.View())
	for range 20 {
		m.Update(scroll(m.formView.x+2, m.formView.y+2, true))
		seen += ansi.Strip(m.View())
	}
	assert.Contains(t, seen, "--last end")
	_, cmd := m.Update(key("enter"))
	assert.NotNil(t, cmd)

	m = open(100, 20, false)
	_, cmd = m.Update(key("enter"))
	assert.NotNil(t, cmd, "the user's own values need no reading")
}

// A line break inside a line of a box does not push the rest down.
func TestBoxKeepsItsHeight(t *testing.T) {
	got := box([]string{"one\n\ntwo", "three"}, 20, 4, "", "", "", false)
	assert.Len(t, strings.Split(got, "\n"), 4)
	assert.Contains(t, ansi.Strip(got), "one  two")
}

func TestModalKeys(t *testing.T) {
	m := openModal(t, 120, 40, "local")
	f := m.form
	// tab through the fields reaches every button, in their order
	for f.cursor < len(f.fields) {
		m.Update(key("tab"))
	}
	assert.Equal(t, f.scanButton(), f.cursor)
	m.Update(key("tab"))
	assert.Equal(t, f.connectButton(), f.cursor)
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	assert.Equal(t, f.cancelButton(), f.cursor)
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	assert.Equal(t, f.connectButton(), f.cursor)
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	assert.Equal(t, f.cancelButton(), f.cursor)
	_, cmd := m.Update(key("enter"))
	require.NotNil(t, cmd)
	m.Update(cmd())
	assert.Equal(t, screenHome, m.screen)

	m = openModal(t, 120, 40, "local")
	_, cmd = m.Update(key("ctrl+r"))
	require.NotNil(t, cmd)
	require.IsType(t, startScanMsg{}, cmd())
	assert.Contains(t, ansi.Strip(m.View()), "cnspec scan local")
}
