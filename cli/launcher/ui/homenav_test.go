// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// homeNav is home with the input focused and empty, drawn.
func homeNav(t *testing.T, w, h int) *model {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	m.screen, m.dockFocus = screenHome, true
	m.View()
	require.Len(t, m.quickActs, 3)
	return m
}

// With the input empty, ←→ reach the quick actions and enter runs one;
// typing goes back to the input; tab goes input → actions → chip → input;
// esc returns to the input; shift+tab switches Ask and MQL.
func TestHomeKeys(t *testing.T) {
	for _, size := range [][2]int{{200, 50}, {49, 45}} {
		m := homeNav(t, size[0], size[1])
		m.Update(key("right"))
		assert.Equal(t, homeActions, m.homeFocus)
		assert.Equal(t, 0, m.quick)
		m.Update(key("right"))
		m.Update(key("right"))
		m.Update(key("right"))
		assert.Equal(t, 2, m.quick, "stops at the last")
		assert.Contains(t, ansi.Strip(m.View()), "esc input", "the footer says how to get back")
		m.Update(key("left"))
		assert.Equal(t, 1, m.quick)
		_, cmd := m.Update(key("enter"))
		drive(m, cmd)
		assert.True(t, m.agent.mql, "Query with MQL ran")
		assert.Equal(t, homeInput, m.homeFocus)

		// typing edits the input again
		m = homeNav(t, size[0], size[1])
		m.Update(key("left"))
		assert.Equal(t, 2, m.quick, "← starts at the last")
		m.Update(key("x"))
		assert.Equal(t, homeInput, m.homeFocus)
		assert.Equal(t, "x", m.agent.input)
		m.Update(key("left"))
		assert.Equal(t, homeInput, m.homeFocus, "with text, ← moves the cursor")
		assert.Equal(t, 0, m.agent.cursor())

		// tab cycles; esc returns; enter on the chip opens the menu
		m = homeNav(t, size[0], size[1])
		m.Update(key("tab"))
		assert.Equal(t, homeActions, m.homeFocus)
		m.Update(key("tab"))
		assert.Equal(t, homeChip, m.homeFocus)
		m.Update(key("tab"))
		assert.Equal(t, homeInput, m.homeFocus)
		m.Update(key("tab"))
		m.Update(key("esc"))
		assert.Equal(t, homeInput, m.homeFocus)
		assert.Equal(t, screenHome, m.screen, "esc only left the actions")
		m.Update(key("tab"))
		m.Update(key("tab"))
		_, cmd = m.Update(key("enter"))
		drive(m, cmd)
		assert.Equal(t, screenConn, m.screen)

		// shift+tab switches Ask and MQL, from anywhere on home
		m = homeNav(t, size[0], size[1])
		mql := m.agent.mql
		m.Update(key("shift+tab"))
		assert.NotEqual(t, mql, m.agent.mql)
		assert.Contains(t, ansi.Strip(m.View()), "shift+tab")
	}
}
