// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
)

// connectWith fills in a form and taps Connect.
func connectWith(t *testing.T, m *model, conn string, values map[string]string) *connection {
	t.Helper()
	m.Update(openFormMsg{conn: connector(t, conn)})
	m.form.prefill(values)
	m.View()
	v := m.formView
	_, cmd := m.Update(click(v.x+v.connect[0], v.y+v.buttons))
	require.NotNil(t, cmd, "Connect is a tap target")
	drive(m, cmd)
	require.Equal(t, screenHome, m.screen, "a connection goes home, the chip on it")
	return m.shell.active
}

func TestConnectQueryScan(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	ran := fakeShell(t, m)
	var scanned []command
	m.startScan = func(c command) (*scanRun, error) {
		scanned = append(scanned, c)
		return &scanRun{cmd: c, argv: c.argv(), started: time.Now(), msgs: make(chan tea.Msg, 1), cancel: func() {}, dir: t.TempDir()}, nil
	}

	c := connectWith(t, m, "ssh", map[string]string{"user@host": "admin@box", "password": secret})
	require.NotNil(t, c.session)
	assert.Contains(t, plainLines(m.View())[0], "● ubuntu-box ▾", "the chip names the target")
	openMenu(t, m)
	view := ansi.Strip(m.View())
	for _, want := range []string{"ubuntu-box", "● Connected to ubuntu-box", "▶ Scan", "MQL", "Disconnect"} {
		assert.Contains(t, view, want)
	}
	assert.NotContains(t, view, secret)
	m.Update(key("esc"))

	// MQL on it
	m.Update(key("m"))
	require.True(t, m.dockFocus)
	m.agent.input = "users { name }"
	drive(m, m.send())
	assert.Equal(t, []string{"users { name }"}, *ran)

	// a scan from home runs with the values it connected with: nothing to
	// type again, and no second connection
	require.Equal(t, screenHome, m.screen)
	cmd := m.homeAct("home-scan", 0)
	_, next := m.Update(cmd())
	m.Update(next())
	require.Len(t, scanned, 1)
	assert.Equal(t, []string{secret}, scanned[0].secretValues, "the secret stays in memory for the scan")
	assert.Contains(t, scanned[0].argv(), "admin@box")
	assert.Equal(t, 1, m.shell.opened, "one connection")
	assert.Len(t, m.shell.conns, 2, "the scan's target is the same connection, next to this computer")
	toProgress(t, m)
}

func TestDiscoveredAssets(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	fakeShell(t, m)
	connect := m.shell.connect
	m.shell.connect = func(c command) (*mqlshell.Session, error) {
		s, err := connect(c)
		return s.WithTestAssets(mqlshell.Asset{Name: "ns/default", Platform: "Kubernetes Namespace"},
			mqlshell.Asset{Name: "deploy/web", Platform: "Kubernetes Deployment"}), err
	}
	c := connectWith(t, m, "local", nil)
	openMenu(t, m)
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "ASSETS (3)")
	assert.Contains(t, view, "deploy/web  Kubernetes Deployment")

	// a tap on an asset makes MQL run on it
	at := hitNamed(t, m.cmenu.hits, "asset:2")
	_, cmd := m.Update(click(at.x0, at.y))
	drive(m, cmd)
	assert.Equal(t, screenHome, m.screen)
	assert.Equal(t, 2, c.session.Current())
	assert.Equal(t, "deploy/web", m.targetName())
	assert.True(t, m.agent.mql)
	assert.Contains(t, dockText(m), "MQL runs on deploy/web")
}

func TestDisconnect(t *testing.T) {
	m, _ := agentModel(t)
	fakeShell(t, m)
	connectWith(t, m, "local", nil)
	drive(m, m.slash("/disconnect"))
	assert.Equal(t, screenHome, m.screen, "it asks first")
	later()
	m.Update(key("left")) // to Disconnect
	_, cmd := m.Update(key("enter"))
	drive(m, cmd)
	assert.Equal(t, screenHome, m.screen)
	assert.Empty(t, m.shell.conns)
	assert.Nil(t, m.shell.active)
	assert.Contains(t, plainLines(m.View())[0], "○ No target ▾")
	assert.Contains(t, dockText(m), "disconnected from This computer")
	_, err := agentQuery(t, m, `{"mql":"users"}`)
	assert.ErrorContains(t, err, noTarget)
}

func TestSeveralConnections(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	fakeShell(t, m)
	a := connectWith(t, m, "local", nil)
	b := connectWith(t, m, "ssh", map[string]string{"user@host": "admin@box"})
	require.NotSame(t, a, b)
	assert.Same(t, b, m.shell.active)

	// the menu lists the other one; a tap switches the chip to it
	openMenu(t, m)
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "OTHER CONNECTIONS")
	at := hitNamed(t, m.cmenu.hits, "switch")
	_, cmd := m.Update(click(at.x0, at.y))
	drive(m, cmd)
	assert.Same(t, a, m.shell.active)
	assert.Equal(t, screenHome, m.screen)
	assert.Contains(t, plainLines(m.View())[0], "This computer")
	runLine(m, "/connect 2")
	assert.Same(t, b, m.shell.active)

	// the agent can query another connection; it never switches the chip
	_, err := agentQuery(t, m, `{"mql":"users","connection":"1"}`)
	require.NoError(t, err)
	assert.Same(t, b, m.shell.active, "the agent's query does not switch the target")
	_, err = agentQuery(t, m, `{"mql":"users","connection":"9"}`)
	assert.ErrorContains(t, err, `no connection "9"`)
}

func TestAgentConnectMode(t *testing.T) {
	m, fake := agentModel(t)
	fakeShell(t, m)
	runLine(m, "hello") // a session, to be told what the user did
	require.Eventually(t, func() bool { return m.agent.session != nil }, time.Second, time.Millisecond)
	m.agent.busy = false

	out, err := callTool(t, m, "scan", `{"connector":"ssh","mode":"connect","values":{"user_host":"admin@box"}}`)
	require.NoError(t, err)
	assert.Contains(t, out, "connect or cancel")
	openOffer(t, m)
	require.Equal(t, screenForm, m.screen)
	assert.Equal(t, m.form.connectButton(), m.form.cursor, "Connect is focused")
	_, cmd := m.Update(key("enter"))
	require.NotNil(t, cmd)
	_, cmd = m.Update(cmd())
	drive(m, cmd)
	assert.Equal(t, screenHome, m.screen)
	require.Eventually(t, func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.prompts) == 2
	}, time.Second, time.Millisecond)
	assert.Contains(t, fake.prompts[1], "The user connected to")

	_, err = callTool(t, m, "scan", `{"connector":"ssh","mode":"later"}`)
	assert.ErrorContains(t, err, "mode must be one of scan, connect, vuln, sbom, aibom, discover")
}

// TestConnectionSecrets: nothing the user sees or the agent gets has the
// secret a connection was opened with.
func TestConnectionSecrets(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	fakeShell(t, m)
	fakeScans(t, m)
	connectWith(t, m, "ssh", map[string]string{"user@host": "admin@box", "password": secret})
	scanWith(t, m, "ssh", map[string]string{"user@host": "admin@box", "password": secret})
	assert.Len(t, m.shell.conns, 2, "the scan reused the connection, next to this computer")

	var seen []string
	seen = append(seen, m.View())
	m.goHome()
	seen = append(seen, m.View())
	openMenu(t, m)
	seen = append(seen, m.View(), dockText(m))
	out, err := callTool(t, m, "findings", `{"action":"history"}`)
	require.NoError(t, err)
	seen = append(seen, out)
	var h struct{ Scans []struct{ Connection string } }
	require.NoError(t, json.Unmarshal([]byte(out), &h))
	assert.Equal(t, "#2 ubuntu-box", h.Scans[0].Connection, "history names the connection")
	for _, s := range seen {
		assert.NotContains(t, s, secret)
	}
}

func TestMenuSizes(t *testing.T) {
	for _, sz := range append([][2]int{{200, 50}, {140, 45}}, phoneSizes...) {
		m, _ := agentModel(t)
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		fakeShell(t, m)
		connectWith(t, m, "local", nil)
		checkStack(t, "home", m)
		openMenu(t, m)
		view := m.View()
		checkStack(t, "menu", m)
		assert.True(t, strings.Contains(ansi.Strip(view), "Scan"), "%v: the Scan button shows", sz)
		assert.Contains(t, ansi.Strip(view), "Connect a target", "%v", sz)
	}
}

func TestQuitDisconnects(t *testing.T) {
	m, _ := agentModel(t)
	fakeShell(t, m)
	connectWith(t, m, "local", nil)
	connectWith(t, m, "ssh", map[string]string{"user@host": "admin@box", "password": secret})
	m.closeShell()
	assert.Empty(t, m.shell.conns)
	assert.Nil(t, m.shell.active)
}

// /connect with a name that is no open connection connects that target: its
// form when the words name one connector, the catalog on them otherwise. A
// number stays a connection's number.
func TestConnectCommandOpensTarget(t *testing.T) {
	m, _ := slashModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})

	drive(m, m.runLocal("connect", "ssh"))
	require.Equal(t, screenForm, m.screen, "one connector by name: its form")
	assert.Equal(t, "ssh", m.form.conn.Name)
	assert.True(t, m.form.connectFirst, "to connect, not to scan")
	m.Update(key("esc"))

	m.screen = screenHome
	drive(m, m.runLocal("connect", "kube"))
	if m.screen == screenPicker {
		assert.Equal(t, "kube", m.start.query, "several match: the catalog, searched")
		assert.True(t, m.start.connect)
	} else {
		require.Equal(t, screenForm, m.screen)
		assert.True(t, m.form.connectFirst)
	}

	m.screen = screenHome
	drive(m, m.runLocal("connect", "9"))
	assert.Equal(t, screenHome, m.screen, "a number is a connection, and there is no ninth")
	assert.Contains(t, dockText(m), `no connection "9"`)
}
