// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func motion(x, y int) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft}
}

func release(x, y int) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft}
}

// A drag of the border between Browse and the catalog resizes them, as a
// share of the width; a double-click puts it back.
func TestDragSide(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 50})
	m.openPicker()
	m.View()
	l := m.start.layout()
	y := lipgloss.Height(l.header) + l.gap + 3
	before := l.sideW
	m.Update(click(l.sideW, y))
	require.Equal(t, "side", m.drag)
	assert.True(t, m.start.dragging, "the borders turn the accent")
	m.Update(motion(before+20, y))
	m.Update(release(before+20, y))
	assert.Empty(t, m.drag)
	assert.Equal(t, before+21, m.start.layout().sideW)

	// a terminal resize keeps the share
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 50})
	assert.InDelta(t, float64(before+21)/2, float64(m.start.layout().sideW), 1)
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 50})

	// a double-click resets it
	l = m.start.layout()
	m.Update(click(l.sideW, y))
	m.Update(release(l.sideW, y))
	m.Update(click(l.sideW, y))
	assert.Equal(t, before, m.start.layout().sideW)

	// motion without a drag does nothing; nor does a drag elsewhere
	m.Update(motion(5, 5))
	assert.Empty(t, m.drag)
}

// The dock's top rule sets its height: dragging the collapsed dock up
// opens it; ctrl+↑/↓ do it by keys.
func TestDragDock(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 50})
	overHome(t, m) // home has no splitter: the chat is the screen
	m.View()
	require.False(t, m.agent.expanded)
	x := 100
	y := m.dock.y
	m.Update(click(x, y))
	require.Equal(t, "dock", m.drag)
	m.Update(motion(x, 20))
	m.Update(release(x, 20))
	assert.True(t, m.agent.expanded)
	m.View()
	assert.InDelta(t, 50-1-20, m.dock.h, 1)
	h := m.dock.h
	m.Update(key("ctrl+up"))
	m.View()
	assert.Equal(t, h+2, m.dock.h)
	m.Update(click(x, m.dock.y)) // a double-click resets it
	m.Update(release(x, m.dock.y))
	m.Update(click(x, m.dock.y))
	assert.Zero(t, m.dockFrac)
}
