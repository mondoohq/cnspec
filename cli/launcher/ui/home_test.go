// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The agent hears the chip's target with the first question, and again
// with the next question after the user switched it; never a secret.
func TestTargetInContext(t *testing.T) {
	m, fake, waiter := agentSession(t)
	fakeShell(t, m)
	require.Len(t, fake.prompts, 1)
	assert.Contains(t, fake.prompts[0], "[cnspec] The current target is This computer")
	assert.True(t, strings.HasSuffix(fake.prompts[0], "hi"))

	m.agent.busy = false
	runLine(m, "and now?")
	waiter = pump(t, m, waiter)
	require.Len(t, fake.prompts, 2)
	assert.Equal(t, "and now?", fake.prompts[1], "no change, no line")

	connectWith(t, m, "ssh", map[string]string{"user@host": "admin@box", "password": secret})
	m.agent.busy = false
	runLine(m, "what runs there?")
	pump(t, m, waiter)
	require.Len(t, fake.prompts, 3)
	assert.Contains(t, fake.prompts[2], "[cnspec] The current target is \"ubuntu-box\" (Remote host (SSH) admin@box)")
	assert.True(t, strings.HasSuffix(fake.prompts[2], "what runs there?"))
	for _, p := range fake.prompts {
		assert.NotContains(t, p, secret)
	}
}

// scan without a connector offers a scan of the chip's target: an offer
// the user taps, never a scan by itself; values need a connector.
func TestScanToolCurrentTarget(t *testing.T) {
	m, fake, waiter := agentSession(t)
	var scanned []command
	m.startScan = func(c command) (*scanRun, error) {
		scanned = append(scanned, c)
		return &scanRun{cmd: c, argv: c.argv(), started: time.Now(), msgs: make(chan tea.Msg, 1), cancel: func() {}, dir: t.TempDir()}, nil
	}
	_, err := callTool(t, m, "scan", `{"values":{"user_host":"admin@box"}}`)
	assert.ErrorContains(t, err, "need a connector")
	_, err = callTool(t, m, "scan", `{"mode":"sbom"}`)
	assert.ErrorContains(t, err, "need a connector")

	out, err := callTool(t, m, "scan", `{"reason":"see how it stands"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "current target")
	assert.Equal(t, screenHome, m.screen, "an offer: the agent never takes the screen")
	assert.Empty(t, scanned)
	assert.Contains(t, ansi.Strip(m.View()), "Scan the current target, as the agent proposed ›")

	m.agent.busy = false
	cmd := m.takeOffer(0)
	require.NotNil(t, cmd)
	_, cmd = m.Update(cmd()) // startScanMsg: tell the agent, start the scan
	require.NotNil(t, cmd)
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		batch = tea.BatchMsg{func() tea.Msg { return msg }}
	}
	for _, c := range batch {
		if c != nil {
			m.Update(c()) // one step each: a running scan ticks on
		}
	}
	require.Len(t, scanned, 1)
	assert.Equal(t, "local", scanned[0].conn.Name, "the chip's target")
	pump(t, m, waiter)
	require.Len(t, fake.prompts, 2)
	assert.Contains(t, fake.prompts[1], "The user started cnspec scan local")
}

// Without an agent, home is MQL; once a scan ran, the chat keeps it and
// the welcome does not come back.
func TestNoAgentHome(t *testing.T) {
	for _, sz := range [][2]int{{200, 50}, {140, 45}, {49, 45}} {
		m := noAgentModel(t, sz[0], sz[1])
		view := ansi.Strip(m.View())
		assert.Contains(t, view, "Query This computer with MQL, or scan it", "%v", sz)
		assert.Contains(t, view, "▶ Scan this computer", "%v", sz)
		assert.Contains(t, view, "Connect an agent to talk to cnspec ›", "%v", sz)
		assert.Contains(t, view, "MQL · Connect an agent ›", "%v", sz)
		assert.True(t, m.agent.mql)
		checkStack(t, "home without an agent", m)

		fakeScans(t, m)
		scanWith(t, m, "local", nil)
		m.closeDetails()
		m.goHome()
		m.Update(nil)
		require.Equal(t, screenHome, m.screen)
		view = ansi.Strip(m.View())
		assert.NotContains(t, view, "Query This computer with MQL, or scan it", "%v: the welcome does not come back", sz)
		assert.Contains(t, view, "Scan This computer", "%v: the chat keeps the scan", sz)
		checkStack(t, "home with results", m)
		assert.Equal(t, screenHome, m.screen, "%v", sz)
	}
}

// On a phone the catalog and the menu take the whole screen, with ‹ Back
// to home.
func TestPhonePickerBack(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 49, Height: 45})
	tap(t, m, "connect")
	require.Equal(t, screenPicker, m.screen)
	x, y := find(t, m.View(), headerBack)
	m.Update(click(x+1, y))
	assert.Equal(t, screenHome, m.screen)

	openMenu(t, m)
	x, y = find(t, m.View(), headerBack)
	m.Update(click(x+1, y))
	assert.Equal(t, screenHome, m.screen)
	checkStack(t, "home", m)
}
