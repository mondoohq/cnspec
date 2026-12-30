// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
)

// The chat input edits in the middle: ←→ move the cursor, in Ask and MQL
// mode, collapsed or expanded, and the editing keys work where it is.
func TestInputEditing(t *testing.T) {
	for _, mql := range []bool{false, true} {
		for _, expanded := range []bool{false, true} {
			m, _ := agentModel(t)
			m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
			m.agent.mql, m.agent.expanded, m.dockFocus = mql, expanded, true
			a := m.agent
			typeText(m, "packages { name }")
			m.Update(key("left"))
			m.Update(key("left"))
			m.Update(key("right")) // before the }
			typeText(m, "versionx")
			m.Update(key("backspace"))
			typeText(m, " ")
			assert.Equal(t, "packages { name version }", a.input, "mql=%v expanded=%v", mql, expanded)
			m.Update(key("home"))
			m.Update(key("ctrl+right"))
			typeText(m, ".where(name == \"x\")")
			assert.Equal(t, `packages.where(name == "x") { name version }`, a.input)
			m.Update(key("ctrl+w")) // the word before the cursor: x")
			assert.Equal(t, `packages.where(name == " { name version }`, a.input)
			m.Update(key("end"))
			m.Update(key("alt+left"))
			m.Update(key("ctrl+u"))
			assert.Equal(t, "version }", a.input)
			m.Update(key("ctrl+a"))
			m.Update(key("delete"))
			assert.Equal(t, "ersion }", a.input)
			assert.Contains(t, ansi.Strip(m.View()), "ersion }")
		}
	}
}

// ↑↓ bring back what was sent this session; alt+enter adds a line, and
// ctrl+e goes to the end of the input before it expands the chat.
func TestInputHistoryAndLines(t *testing.T) {
	m, _ := agentModel(t)
	fakeShell(t, m)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	a := m.agent
	a.mql, m.dockFocus = true, true
	for _, q := range []string{"asset.name", "users.length"} {
		typeText(m, q)
		m.agent.remember(a.input)
		a.input = ""
	}
	typeText(m, "draft")
	m.Update(key("up"))
	assert.Equal(t, "users.length", a.input)
	m.Update(key("up"))
	assert.Equal(t, "asset.name", a.input)
	m.Update(key("down"))
	m.Update(key("down"))
	assert.Equal(t, "draft", a.input, "the draft comes back")

	m.Update(key("alt+enter"))
	typeText(m, "second")
	assert.Equal(t, "draft\nsecond", a.input)
	m.Update(key("up")) // a line up, not the history
	assert.Equal(t, "draft\nsecond", a.input)
	typeText(m, "!")
	assert.Equal(t, "draft!\nsecond", a.input)
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "draft!")
	assert.Contains(t, view, "second")

	m.Update(key("home"))
	expanded := a.expanded
	m.Update(key("ctrl+e"))
	assert.Equal(t, expanded, a.expanded, "ctrl+e goes to the end first")
	m.Update(key("ctrl+e"))
	assert.NotEqual(t, expanded, a.expanded, "at the end it expands")
}
