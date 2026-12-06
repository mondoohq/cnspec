// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// completeModel is a model in MQL mode on a connected test asset.
func completeModel(t *testing.T, w, h int) *model {
	m, _ := agentModel(t)
	fakeShell(t, m)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	connectWith(t, m, "local", nil)
	m.screen = screenHome
	m.agent.mql, m.agent.expanded, m.dockFocus = true, false, true
	return m
}

// complete types text, then lets the pause pass and the completion run.
func complete(m *model, text string) []string {
	typeText(m, text)
	a := m.agent
	_, cmd := m.Update(completeTickMsg{a.sug.seq, a.completeFor()})
	if cmd != nil {
		m.Update(cmd())
	}
	if !m.suggestOpen() {
		return nil
	}
	var out []string
	for _, s := range a.sug.list {
		out = append(out, s.Text)
	}
	return out
}

func TestMQLCompletion(t *testing.T) {
	for text, want := range map[string][]string{
		"pack":          {"package", "packages"},
		"packages { na": {"name"},
		"users.where(":  {"name", "shell"},
	} {
		m := completeModel(t, 140, 45)
		assert.Equal(t, want, complete(m, text), text)
	}
	m := completeModel(t, 140, 45)
	assert.Contains(t, complete(m, "packages."), "where")

	// the popup shows above the prompt; tab puts the selected one in
	m = completeModel(t, 140, 45)
	require.Equal(t, []string{"package", "packages"}, complete(m, "pack"))
	view := ansi.Strip(m.View())
	assert.Contains(t, view, " packages ")
	m.Update(key("down"))
	m.Update(key("tab"))
	assert.Equal(t, "packages", m.agent.input)
	assert.False(t, m.suggestOpen())

	// enter takes it too, in the middle of the input; esc closes it
	m = completeModel(t, 140, 45)
	complete(m, "packages { na")
	assert.Contains(t, ansi.Strip(m.View()), "name", "the ghost text")
	m.Update(key("enter"))
	assert.Equal(t, "packages { name", m.agent.input)
	complete(m, " ver")
	m.Update(key("esc"))
	assert.False(t, m.suggestOpen())
	assert.True(t, m.dockFocus, "esc closes the popup, nothing else")

	// a tap on a row puts it in; it fits on a phone
	m = completeModel(t, 49, 45)
	complete(m, "users.where(")
	require.True(t, m.suggestOpen())
	drive(m, tap(t, m, "sugg:1"))
	assert.Equal(t, "users.where(shell", m.agent.input)
	for _, l := range plainLines(m.View()) {
		assert.LessOrEqual(t, ansi.StringWidth(l), 49)
	}
}

// Ask mode never completes MQL.
func TestNoCompletionInAsk(t *testing.T) {
	m := completeModel(t, 140, 45)
	m.agent.mql = false
	assert.Empty(t, complete(m, "pack"))
	assert.False(t, m.suggestOpen())
}

// The popup stays inside the dock's box, over the transcript right above
// the prompt's rule, its rows starting at the column of the word being
// completed; the cursor sits right after what was typed, on the ghost's
// first letter.
func TestCompletionPopupInBox(t *testing.T) {
	for _, w := range []int{49, 110, 200} {
		m := completeModel(t, w, 40)
		require.Equal(t, []string{"version"}, complete(m, "packages { name vers"), "%d", w)
		lines := strings.Split(ansi.Strip(m.View()), "\n")
		prompt, row := -1, -1
		for i, l := range lines {
			if strings.Contains(l, "› packages { name vers") {
				prompt = i
			}
			if strings.Contains(l, " version ") && !strings.Contains(l, "›") {
				row = i
			}
		}
		require.True(t, prompt > 0 && row > 0, "%d:\n%s", w, strings.Join(lines, "\n"))
		assert.Equal(t, prompt-2, row, "%d: the popup sits on the prompt's rule", w)
		for _, i := range []int{row, prompt} {
			l := []rune(lines[i])
			assert.Equal(t, '│', l[0], "%d: %q keeps the box's left border", w, lines[i])
			assert.Equal(t, ' ', l[1], "%d: %q keeps the box's padding", w, lines[i])
			assert.Equal(t, '│', l[len(l)-1], "%d: %q keeps the right border", w, lines[i])
			assert.Equal(t, w, ansi.StringWidth(lines[i]), "%d: %q", w, lines[i])
		}
		col := func(l, sub string) int { return ansi.StringWidth(l[:strings.Index(l, sub)]) }
		assert.Equal(t, col(lines[prompt], "vers")-1, col(lines[row], " version"), "%d: the row starts at the word", w)

		// the cursor: what was typed, then the ghost's first letter on the
		// cursor's style, then the rest dim
		raw := strings.Split(m.View(), "\n")[prompt]
		assert.Contains(t, raw, "vers"+styleSelect.Render("ion"), "%d", w)
	}
}

// The popup lies over the transcript: opening it, filtering it and closing
// it moves no other line, and every cell outside its rectangle stays as
// it was, styles and all.
func TestCompletionOverlays(t *testing.T) {
	for _, w := range []int{49, 120, 200} {
		m := completeModel(t, w, 40)
		for _, q := range []string{"users { name shell }", "packages { name }"} {
			m.agent.setInput([]rune(q), len([]rune(q)))
			enter(m)
		}
		typeText(m, "packages { name ve")
		require.False(t, m.suggestOpen())
		base := strings.Split(m.View(), "\n")
		a := m.agent
		_, cmd := m.Update(completeTickMsg{a.sug.seq, a.completeFor()})
		require.NotNil(t, cmd)
		m.Update(cmd())
		require.True(t, m.suggestOpen(), "%d", w)
		with := strings.Split(m.View(), "\n")
		require.Equal(t, len(base), len(with), "%d", w)
		changed := 0
		for i := range base[:len(base)-1] { // the footer says tab completes
			if base[i] == with[i] || strings.Contains(ansi.Strip(base[i]), "› packages { name ve") {
				continue // the prompt line shows the ghost
			}
			changed++
			b, o := termCells(base[i]), termCells(with[i])
			require.Equal(t, len(b), len(o), "%d: line %d keeps its width", w, i)
			// the popup's cells are one run; the rest is the same
			first, last := -1, -1
			for x := range b {
				if b[x] != o[x] {
					if first < 0 {
						first = x
					}
					last = x
				}
			}
			assert.Greater(t, first, 0, "%d: line %d keeps its border", w, i)
			assert.Less(t, last, len(b)-1, "%d: line %d keeps its border", w, i)
		}
		assert.Positive(t, changed, "%d", w)
		assert.LessOrEqual(t, changed, menuHeight(w, 40), "%d: only the popup's rows", w)
	}
}

// The cursor sits in the cell right after what was typed, on the ghost's
// first letter: its column is the width of the prompt's lead and the text.
func TestCursorAfterTypedText(t *testing.T) {
	for _, w := range []int{49, 120, 200} {
		withProfile(t, termenv.TrueColor)
		m := completeModel(t, w, 40)
		typed := "packages { name vers"
		require.NotEmpty(t, complete(m, typed))
		for _, l := range strings.Split(m.View(), "\n") {
			if !strings.Contains(ansi.Strip(l), "› "+typed) {
				continue
			}
			i := strings.Index(l, styleSelect.Render("i"))
			require.GreaterOrEqual(t, i, 0, "%d: the cursor is on the ghost's i: %q", w, l)
			lead := ansi.StringWidth(ansi.Strip(l[:strings.Index(l, "›")])) + 2 // "› "
			assert.Equal(t, lead+ansi.StringWidth(typed), ansi.StringWidth(l[:i]), "%d: the cursor's column", w)
		}
	}
}

// Accepting puts the whole name in, mid-word too: no doubled letters.
func TestCompletionAcceptMidWord(t *testing.T) {
	m := completeModel(t, 140, 45)
	require.Equal(t, []string{"version"}, complete(m, "packages { name vers"))
	m.Update(key("tab"))
	assert.Equal(t, "packages { name version", m.agent.input)

	m = completeModel(t, 140, 45)
	typeText(m, "packages { name vers }")
	for range " }" {
		m.Update(key("left"))
	}
	for range "io" {
		m.Update(key("left"))
	}
	a := m.agent
	_, cmd := m.Update(completeTickMsg{a.sug.seq, a.completeFor()})
	m.Update(cmd())
	require.True(t, m.suggestOpen())
	m.Update(key("tab"))
	assert.Equal(t, "packages { name version }", a.input)
	assert.Equal(t, len([]rune("packages { name version")), a.cursor())
}
