// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/forms"
)

func names(es []entry, idx []int, n int) []string {
	var out []string
	for _, i := range idx[:min(n, len(idx))] {
		out = append(out, es[i].Name)
	}
	return out
}

func TestSearchRanking(t *testing.T) {
	es := newEntries(forms.Catalog(forms.Embedded()))
	cases := []struct {
		query string
		first []string
	}{
		{"aws", []string{"aws"}},              // exact name first
		{"kube", []string{"k8s"}},             // alias prefix beats the category
		{"git", []string{"github", "gitlab"}}, // prefixes, featured first
		{"m365", []string{"ms365"}},           // alias
		{"microsoft 365", []string{"ms365"}},  // every word of the title
		{"postgres", []string{"postgresdb"}},
		{"gwsp", []string{"google-workspace"}}, // scattered letters
	}
	for _, c := range cases {
		got := search(es, c.query)
		require.NotEmpty(t, got, c.query)
		assert.Equal(t, c.first, names(es, got, len(c.first)), c.query)
	}
	assert.Empty(t, search(es, "zzzz-nothing"))
	assert.Empty(t, search(es, "  "))

	// The category matches too, after the names.
	got := names(es, search(es, "kube"), 10)
	assert.Contains(t, got, "helm")
}

func TestStartGrouping(t *testing.T) {
	s := newStart(forms.Catalog(forms.Embedded()))
	require.Equal(t, catFeatured, s.cats[0])
	require.Equal(t, catAll, s.cats[1])
	assert.Equal(t, len(featured), len(s.shown), "every featured connector exists")
	for i, f := range featured {
		assert.Equal(t, f.name, s.entries[s.shown[i]].Name, "featured order")
	}
	assert.Equal(t, len(s.entries), s.counts[catAll])

	// The categories follow forms.CategoryOrder and add up to All.
	total := 0
	for _, c := range s.cats[2:] {
		total += s.counts[c]
	}
	assert.Equal(t, s.counts[catAll], total)

	s.cat = 2 + 2 // the third category
	s.refresh()
	for _, i := range s.shown {
		assert.Equal(t, s.cats[s.cat], s.entries[i].Category)
	}
}

func TestStartKeys(t *testing.T) {
	m := newModel(forms.Catalog(forms.Embedded()), Options{})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.openPicker()
	for _, k := range "kube" {
		m.Update(key(string(k)))
	}
	assert.Equal(t, "kube", m.start.query)
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "Matches · 6 of")
	e, _ := m.start.selected()
	assert.Equal(t, "k8s", e.Name, "the best match is selected")
	assert.Equal(t, "k8s", m.start.entries[m.start.shown[0]].Name, "and shown first")
	// the first card of the matches is Kubernetes
	assert.Less(t, strings.Index(view, "Kubernetes"), strings.Index(view, "Docker"))

	_, cmd := m.Update(key("enter"))
	require.NotNil(t, cmd)
	m.Update(cmd())
	require.Equal(t, screenForm, m.screen)
	assert.Equal(t, "k8s", m.form.conn.Name)

	m.Update(key("esc"))
	m.Update(key("esc"))
	assert.Equal(t, "", m.start.query, "esc clears the search")

	// tab and shift+tab move between the panes; the picker has no chat
	m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	assert.Equal(t, focusSidebar, m.start.focus)
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	assert.Equal(t, focusCatalog, m.start.focus)
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	assert.False(t, m.dockFocus)
	assert.Equal(t, focusSidebar, m.start.focus)
	m.Update(tea.KeyMsg{Type: tea.KeyTab})

	// typing in the Browse pane searches too
	m.start.focus = focusSidebar
	m.Update(key("a"))
	assert.Equal(t, "a", m.start.query)
	assert.Equal(t, focusCatalog, m.start.focus)
	m.Update(key("esc"))

	// left from the first column moves to the categories
	m.Update(key("left"))
	assert.Equal(t, focusSidebar, m.start.focus)
	m.Update(key("down"))
	assert.Equal(t, catAll, m.start.cats[m.start.cat])
	m.Update(key("right"))
	assert.Equal(t, focusCatalog, m.start.focus)
}

// TestStartFits renders the start screen at common sizes: no line may be
// wider than the terminal, nor the screen taller.
func TestStartFits(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {100, 30}, {120, 40}, {200, 50}, {60, 20}} {
		m := newModel(forms.Catalog(forms.Embedded()), Options{})
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, q := range []string{"", "a", "kube"} {
			m.start.query = q
			m.start.refresh()
			view := m.View()
			lines := strings.Split(view, "\n")
			assert.LessOrEqual(t, len(lines), size[1], "%v %q height", size, q)
			for _, l := range lines {
				assert.LessOrEqual(t, ansi.StringWidth(l), size[0], "%v %q: %s", size, q, ansi.Strip(l))
			}
		}
		// and the form of a connector
		m.Update(openFormMsg{conn: connector(t, "aws")})
		lines := strings.Split(m.View(), "\n")
		assert.LessOrEqual(t, len(lines), size[1], "%v form height", size)
		for _, l := range lines {
			assert.LessOrEqual(t, ansi.StringWidth(l), size[0], "%v form: %s", size, ansi.Strip(l))
		}
	}
}

func TestPhoneStart(t *testing.T) {
	withProfile(t, termenv.TrueColor)
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 45, Height: 30})
	m.openPicker()
	l := m.start.layout()
	require.True(t, l.sidebarHidden)
	require.True(t, l.tall, "the list shows the pixel icons")

	// a tap on a category chip shows it
	view := m.View()
	x, y := find(t, view, " All ")
	m.Update(click(x+1, y))
	assert.Equal(t, catAll, m.start.cats[m.start.cat])
	// → moves to the next category
	m.Update(key("right"))
	assert.Equal(t, 2, m.start.cat)

	// a tap on an entry selects it, a second one opens it
	m.start.cat = slices.Index(m.start.cats, catFeatured)
	m.start.refresh()
	view = m.View()
	x, y = find(t, view, "AWS account")
	m.Update(click(x, y))
	e, _ := m.start.selected()
	require.Equal(t, "aws", e.Name)
	_, cmd := m.Update(click(x, y+1)) // anywhere on its three lines
	require.NotNil(t, cmd)
	m.Update(cmd())
	assert.Equal(t, screenForm, m.screen)
}
