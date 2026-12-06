// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
)

// homeScan starts a scan of this computer from home's button, with a
// progress stream; it never prints.
func homeScan(t *testing.T, m *model, stream string) {
	t.Helper()
	m.startScan = func(cmd command) (*scanRun, error) {
		return &scanRun{cmd: cmd, argv: cmd.argv(), started: time.Now().Add(-24 * time.Second), msgs: make(chan tea.Msg, 1),
			cancel: func() {}, dir: t.TempDir(), nudge: make(chan tea.Msg, 1), prog: readStream(t, stream)}, nil
	}
	_, cmd := m.Update(startScanMsg{cmd: command{conn: connector(t, "local")}, replace: true})
	m.Update(cmd())
}

// A scan started on home runs in the chat as one entry, like a coding
// agent's tool: it updates in place, the input keeps the keys, and it
// ends as one line that opens the results.
func TestScanInChat(t *testing.T) {
	for _, sz := range [][2]int{{200, 50}, {49, 45}} {
		m, _ := agentModel(t)
		fakeScans(t, m)
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		homeScan(t, m, streamV1)
		require.Equal(t, screenHome, m.screen, "%v: no progress screen", sz)
		assert.True(t, m.dockFocus, "%v", sz)
		view := ansi.Strip(m.View())
		assert.Contains(t, view, "⏺ Scan This computer", "%v", sz)
		assert.Contains(t, view, "scanning… 24s · 75% · 1 of 2 assets", "%v", sz)
		assert.Contains(t, view, "◌ db-1", "%v", sz)
		assert.Contains(t, view, "■ Stop · Details ›", "%v", sz)
		if sz[0] >= 60 {
			assert.Contains(t, view, "(cnspec scan local)", "%v", sz)
		}
		checkStack(t, "a scan in the chat", m)

		// the chat goes on: text types, a question is asked
		for _, k := range "show users" {
			m.Update(key(string(k)))
		}
		assert.Equal(t, "show users", m.agent.input, "%v", sz)
		assert.True(t, m.scanning())

		// a tick draws the live entry again, from the cache for the rest
		m.agent.entries = append([]chatEntry{{kind: chatNote, text: "earlier"}}, m.agent.entries...)
		m.View()
		cached := m.agent.cache[m.agent.base]
		require.NotNil(t, cached)
		m.Update(spinner.TickMsg{ID: m.spinner.ID()})
		m.View()
		assert.Same(t, cached, m.agent.cache[m.agent.base], "the note is not drawn again")

		// done: a step like a query's, Details › opens the pane on it
		endScan(t, m, doneWith(t, writeReport(t, m)))
		require.Equal(t, screenHome, m.screen, "%v", sz)
		view = ansi.Strip(m.View())
		assert.NotContains(t, view, "■ Stop", "%v", sz)
		assert.Contains(t, view, "Scan This computer", "%v", sz)
		assert.Contains(t, view, "✓ grade F (0) · 2 failed", "%v", sz)
		assert.Contains(t, view, "Details ›", "%v", sz)
		assert.Regexp(t, `✗ (CRITICAL|HIGH)`, view, "%v: the worst failed checks", sz)
		cmd := tap(t, m, "step")
		drive(m, cmd)
		assert.Equal(t, screenHome, m.screen, "%v", sz)
		require.NotNil(t, m.details, "%v", sz)
	}
}

// Stop stops the scan; Details › opens its progress screen; a failed scan
// says why in its line.
func TestScanInChatStopDetails(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	homeScan(t, m, streamV1)
	stopped := false
	m.scan.cancel = func() { stopped = true }
	tap(t, m, "scan-stop")
	assert.True(t, stopped)

	tap(t, m, "scan-details")
	require.Equal(t, screenScan, m.screen)
	m.Update(key("esc"))
	require.Equal(t, screenHome, m.screen)

	m.Update(scanDoneMsg{run: m.scan, err: errors.New("exit status 1"), loadErr: errors.New("no report")})
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "✗ Scan failed: exit status 1 · Details ›")
	assert.Equal(t, 1, strings.Count(view, "Scan failed"))
}

// Connecting is a step in the chat too: connecting, then connected or why
// not. The secret never shows.
func TestConnectInChat(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	fakeShell(t, m)
	connectWith(t, m, "ssh", map[string]string{"user@host": "admin@box", "password": secret})
	view := ansi.Strip(m.View())
	assert.Regexp(t, `⏺ Connect ssh admin@box · ✓ connected to ubuntu-box`, view)
	assert.NotContains(t, view, secret)

	m.shell.connect = func(command) (*mqlshell.Session, error) { return nil, errors.New("connection refused") }
	c := m.setTarget(command{conn: connector(t, "ssh"), values: map[string]string{"user@host": "root@db"}})
	_, _ = m.Update(m.connectConn(c)())
	view = ansi.Strip(m.View())
	assert.Contains(t, view, "✗ Connect ssh")
	assert.Contains(t, view, "  ⎿  connection refused")
}
