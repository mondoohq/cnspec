// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

// overHome shows a run's output, a screen over home with the chat docked
// under it.
func overHome(t *testing.T, m *model) {
	t.Helper()
	m.openOutput(m.addRun(command{conn: connector(t, "local"), mode: "sbom"}, "openssl 3.0\n"))
	m.dockFocus = false
	m.Update(nil)
}

func TestDockTaps(t *testing.T) {
	for _, size := range [][2]int{{120, 40}, {45, 30}} {
		m, fake := agentModel(t)
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		overHome(t, m)
		m.agent.found = append(m.agent.found, agent.Found{Spec: agent.Spec{ID: "other", Name: "Other Agent"}})

		// Ask and MQL, in the title (a small screen's one-line dock has none)
		if size[0] > 100 {
			tap(t, m, "mql")
			assert.True(t, m.agent.mql, "%v", size)
			tap(t, m, "ask")
			assert.False(t, m.agent.mql)
			assert.True(t, m.dockFocus, "a tap on the dock focuses it")
		}

		// expand and collapse
		tap(t, m, "expand")
		assert.True(t, m.agent.expanded)
		tap(t, m, "collapse")
		assert.False(t, m.agent.expanded)

		// Send sends what was typed
		for _, r := range "hello" {
			m.Update(key(string(r)))
		}
		waiter := pump(t, m, tap(t, m, "send"))
		require.Len(t, fake.prompts, 1, "%v", size)
		assert.True(t, m.agent.expanded)
		assert.Contains(t, ansi.Strip(m.View()), "It is fine.")
		fits(t, m.View(), size[0], size[1])

		// Allow once and Deny answer a permission request
		for _, r := range "may I have permission" {
			m.Update(key(string(r)))
		}
		m.Update(key("enter"))
		waiter = pump(t, m, waiter)
		require.NotNil(t, m.agent.asking())
		fits(t, m.View(), size[0], size[1])
		later()
		pump(t, m, append([]tea.Cmd{tap(t, m, "ask-yes")}, waiter)[1])
		require.NotNil(t, fake.reply.Selected)
		assert.Equal(t, acp.PermissionOptionId("ok"), fake.reply.Selected.OptionId)

		// the wheel scrolls the conversation
		m.View()
		m.Update(scroll(2, m.dock.y+m.dock.transcript[0], false))
		m.View()
		if m.agent.scroll > 0 {
			tap(t, m, "end")
			assert.Zero(t, m.agent.scroll)
		}

		// a tap above the dock gives the screen the keys again
		tap(t, m, "collapse")
		m.View()
		m.Update(click(2, 1))
		assert.False(t, m.dockFocus, "%v", size)
	}
}

func TestDockTab(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	assert.True(t, m.dockFocus, "home: the chat")
	m.Update(key("tab"))
	assert.True(t, m.dockFocus, "home has nothing else to focus")
	assert.Equal(t, screenHome, m.screen)

	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	m.dockFocus = false
	m.showResults(coll)
	assert.True(t, m.paneKeys(), "the results have the keys")
	m.Update(key("tab"))
	assert.True(t, m.inputFocus())
	m.Update(key("tab"))
	assert.True(t, m.paneKeys())
}

func TestDockSmallScreen(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 45, Height: 30})
	overHome(t, m)
	view := ansi.Strip(m.View())
	lines := strings.Split(view, "\n")
	// collapsed: three lines, the rule with ▴ to expand, the prompt and
	// the box's bottom
	assert.Contains(t, lines[len(lines)-4], "▴")
	assert.Contains(t, lines[len(lines)-3], "Ask")
	assert.Contains(t, lines[len(lines)-2], "╰")
	tap(t, m, "expand")
	view = ansi.Strip(m.View())
	assert.Contains(t, view, "‹ Back", "the expanded dock fills the screen")
	assert.NotContains(t, view, "openssl")
	tap(t, m, "collapse")
	assert.Contains(t, ansi.Strip(m.View()), "openssl")
}

// The dock's status line follows the answer as it streams in, though it is
// drawn only when something changed.
func TestLastLineFollows(t *testing.T) {
	m, _ := agentModel(t)
	m.agent.entries = append(m.agent.entries, chatEntry{kind: chatAgent, text: "first"})
	assert.Equal(t, "first", lastLine(m.agent))
	m.agent.appendText(chatAgent, " and **more**")
	assert.Equal(t, "first and more", lastLine(m.agent))
	m.agent.entries = append(m.agent.entries, chatEntry{kind: chatUser, text: "q"})
	assert.Equal(t, "first and more", lastLine(m.agent), "a question is skipped")
	m.agent.entries = append(m.agent.entries, chatEntry{kind: chatNote, text: "a note"})
	assert.Equal(t, "a note", lastLine(m.agent))
}

// TestSuggestionsAreNotASelect: a text field with suggestions, such as
// the SSH target with known hosts, is typed into; only a select field
// shows ◂ ▸.
func TestSuggestionsAreNotASelect(t *testing.T) {
	f := newForm(connector(t, "ssh"), func(source string) []string { return []string{"web1", "web2"} })
	i := f.cursor
	require.True(t, f.typed(i))
	v := ansi.Strip(f.valueView(i))
	assert.NotContains(t, v, "◂")
	assert.NotContains(t, v, "▸")
	assert.Contains(t, v, "↑↓ 2 suggestions")
	// ←→ move the cursor in the text; ↑↓ and alt+←→ cycle the suggestions
	f.Update(key("down"))
	assert.Equal(t, "web1", f.input.Value())
	f.Update(tea.KeyMsg{Type: tea.KeyRight, Alt: true})
	assert.Equal(t, "web2", f.input.Value())
	f.Update(key("left"))
	assert.Equal(t, "web2", f.input.Value())
	assert.Equal(t, i, f.cursor)
	f.focus(i + 1)
	assert.NotContains(t, ansi.Strip(f.valueView(i)), "suggestions", "only while it is focused")

	// a select field keeps its arrows
	f = newForm(connector(t, "k8s"), nil)
	for j, fd := range f.fields {
		if !f.typed(j) && len(f.options[j]) > 0 && fd.Strict {
			assert.Contains(t, ansi.Strip(f.valueView(j)), "◂ ")
		}
	}
}

// TestChipsAreWhole: the chip row shows whole chips; ‹ and › have
// columns of their own.
func TestChipsAreWhole(t *testing.T) {
	for _, w := range []int{40, 45, 49} {
		m, _ := agentModel(t)
		m.Update(tea.WindowSizeMsg{Width: w, Height: 45})
		for c := range m.start.cats {
			m.start.cat = c
			line, spans := m.start.chips(w - 4)
			plain := ansi.Strip(line)
			assert.LessOrEqual(t, ansi.StringWidth(plain), w-4)
			scrolled := spans[0][0] < 0
			assert.Equal(t, scrolled, strings.HasPrefix(plain, "‹ "), "%d %q", w, plain)
			for i, cat := range m.start.cats {
				sp := spans[i]
				if sp[0] < 0 {
					continue
				}
				got := ansi.Cut(plain, sp[0], sp[1])
				assert.Equal(t, " "+cat+" ", got, "%d: chip %q whole", w, cat)
			}
			assert.GreaterOrEqual(t, spans[c][0], 0, "%d: the selected chip is shown", w)
		}
	}
}

// TestStringResultsRaw: a string result shows as its text, lines and all;
// structured results stay JSON.
func TestStringResultsRaw(t *testing.T) {
	assert.Equal(t, "uid=0(root)\ngroups=0(root)", resultText(`"uid=0(root)\ngroups=0(root)\n"`))
	assert.Equal(t, "[\n  1,\n  2\n]", resultText(`[1,2]`))
}

// TestDockEmptyState: an empty conversation says what the dock does, and
// each part is a tap target.
func TestDockEmptyState(t *testing.T) {
	for _, sz := range [][2]int{{140, 45}, {49, 45}, {40, 20}} {
		m, _ := agentModel(t)
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		overHome(t, m)
		m.Update(key("ctrl+e"))
		view := ansi.Strip(m.View())
		assert.Contains(t, view, "Ask cnspec", "%v", sz)
		assert.Contains(t, view, "/ for commands", "%v", sz)
		assert.Contains(t, view, "MQL to query live", "%v", sz)
		checkStack(t, "empty dock", m)

		tap(t, m, "slash")
		assert.Equal(t, "/", m.agent.input)
		assert.True(t, m.menuOpen())
		m.agent.input = ""
		tap(t, m, "mql")
		assert.True(t, m.agent.mql)
	}
}

// TestHomeEmpty: home before anything was said asks about the chip's
// target and offers the quick actions as buttons, each a tap target.
func TestHomeEmpty(t *testing.T) {
	for _, sz := range [][2]int{{200, 50}, {140, 45}, {49, 45}} {
		m, _ := agentModel(t)
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		view := ansi.Strip(m.View())
		assert.Contains(t, view, "What do you want to know about This computer?", "%v", sz)
		for _, b := range []string{"▶ Scan this computer", "⌕ Query with MQL", "+ Connect a target…"} {
			assert.Contains(t, view, b, "%v", sz)
		}
		assert.Contains(t, view, "Ask about This computer…", "%v: the prompt names the target", sz)
		checkStack(t, "home", m)

		tap(t, m, "home-mql")
		assert.True(t, m.agent.mql)
		assert.True(t, m.dockFocus)
		tap(t, m, "connect")
		assert.Equal(t, screenPicker, m.screen)
		m.Update(key("esc"))
		assert.Equal(t, screenHome, m.screen)
		cmd := tap(t, m, "home-scan")
		require.NotNil(t, cmd)
		msg, ok := cmd().(startScanMsg)
		require.True(t, ok)
		assert.Equal(t, "local", msg.cmd.conn.Name, "▶ Scan scans the chip's target")
	}
}
