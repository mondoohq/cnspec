// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func quits(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

// ctrl+c, as in Claude Code: it stops what runs, else clears the input,
// else asks for a second one within 2s to quit.
func TestCtrlCLadder(t *testing.T) {
	// interrupt, then ctrl+c: does not quit
	m, _ := agentModel(t)
	runLine(m, "hello")
	require.Eventually(t, func() bool { return m.agent.session != nil }, time.Second, time.Millisecond)
	m.agent.busy = true // the agent answers
	m.agent.input = "draft"
	_, cmd := m.Update(key("ctrl+c"))
	assert.False(t, quits(cmd))
	assert.Equal(t, "draft", m.agent.input, "the user's text stays")
	assert.Contains(t, dockText(m), "Interrupted · what should cnspec do instead?")
	m.agent.busy = false // the turn ended
	m.agent.input = ""
	_, cmd = m.Update(key("ctrl+c"))
	assert.False(t, quits(cmd), "the press that stopped the agent does not count")

	// ctrl+c ctrl+c on an idle, empty input quits
	m, _ = agentModel(t)
	m.Update(key("ctrl+c"))
	_, cmd = m.Update(key("ctrl+c"))
	assert.True(t, quits(cmd))

	// ctrl+c, more than 2s, ctrl+c: does not quit
	m, _ = agentModel(t)
	now := time.Now()
	m.clock = func() time.Time { return now }
	m.Update(key("ctrl+c"))
	assert.Contains(t, ansi.Strip(m.View()), "Press ctrl+c again to quit")
	now = now.Add(3 * time.Second)
	assert.NotContains(t, ansi.Strip(m.View()), "Press ctrl+c again to quit")
	_, cmd = m.Update(key("ctrl+c"))
	assert.False(t, quits(cmd))

	// ctrl+c with text clears it; ↑ brings it back
	m, _ = agentModel(t)
	m.dockFocus = true
	m.agent.input = "packages { name }"
	_, cmd = m.Update(key("ctrl+c"))
	assert.False(t, quits(cmd))
	assert.Empty(t, m.agent.input)
	m.Update(key("up"))
	assert.Equal(t, "packages { name }", m.agent.input)

	// esc stops the agent's answer too
	m, _ = agentModel(t)
	runLine(m, "hello")
	require.Eventually(t, func() bool { return m.agent.session != nil }, time.Second, time.Millisecond)
	m.agent.busy, m.dockFocus = true, true
	m.Update(key("esc"))
	assert.Contains(t, dockText(m), "Interrupted")
}
