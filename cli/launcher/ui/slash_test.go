// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	acp "github.com/coder/acp-go-sdk"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

// slashModel is a model with the dock focused.
func slashModel(t *testing.T) (*model, *fakeAgent) {
	m, fake := agentModel(t)
	m.Update(key("tab"))
	require.True(t, m.dockFocus)
	return m, fake
}

func cmdNames(items []slashCmd) []string {
	var out []string
	for _, c := range items {
		out = append(out, c.name)
	}
	return out
}

func TestSlashMenuFilter(t *testing.T) {
	m, _ := slashModel(t)
	assert.False(t, m.menuOpen())
	typeText(m, "/")
	require.True(t, m.menuOpen())
	assert.Len(t, m.agent.menuItems(), len(localCommands))
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "/scan [target]")
	assert.Contains(t, view, "find a target to scan")
	rows := m.agent.menuRows(m.agent.menuItems())
	assert.Equal(t, "the agent's commands show once it has started", rows[len(rows)-1].label)

	typeText(m, "c")
	// names that start with it, then names that contain it
	assert.Equal(t, []string{"connect", "collapse", "clear", "scan", "disconnect", "discover", "policies"}, cmdNames(m.agent.menuItems()))
	typeText(m, "o")
	assert.Equal(t, []string{"connect", "collapse", "disconnect", "discover"}, cmdNames(m.agent.menuItems()))
	m.Update(key("down"))
	assert.Equal(t, 1, m.agent.menuSel)
	m.Update(key("backspace"))
	assert.Equal(t, 0, m.agent.menuSel, "an edit selects the first match again")

	typeText(m, "zz")
	assert.Empty(t, m.agent.menuItems())
	assert.Contains(t, ansi.Strip(m.View()), unknownCommand)

	// esc closes the menu and keeps the input; typing opens it again
	m.Update(key("esc"))
	assert.False(t, m.menuOpen())
	assert.True(t, m.dockFocus)
	assert.Equal(t, "/czz", m.agent.input)
	m.Update(key("backspace"))
	assert.True(t, m.menuOpen())
}

func TestSlashCompletion(t *testing.T) {
	m, _ := slashModel(t)
	typeText(m, "/sc")
	m.Update(key("tab"))
	assert.Equal(t, "/scan ", m.agent.input)
	assert.True(t, m.dockFocus, "tab completes; it does not move the focus")
	assert.False(t, m.menuOpen(), "the menu closes once the arguments start")
	help, _ := footerLine(m.View())
	assert.NotContains(t, help, "complete")
}

func TestSlashMenuHelp(t *testing.T) {
	m, _ := slashModel(t)
	typeText(m, "/")
	help, _ := footerLine(m.View())
	assert.Contains(t, help, "tab complete")
	assert.Contains(t, help, "esc close menu")
}

// run types a command and runs it.
func runLine(m *model, line string) {
	if m.details != nil && !m.paneSplit() {
		m.closeDetails() // the user went back to the chat
	}
	m.focusPane(false)
	m.agent.input = line
	_, cmd := m.Update(key("enter"))
	if m.agent.busy { // sent to the agent: its events never end
		pump(nil, m, cmd)
		return
	}
	drive(m, cmd)
}

func TestLocalCommands(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)

	t.Run("scan", func(t *testing.T) {
		m, fake := slashModel(t)
		m.agent.input = "/scan"
		cmd := m.send()
		require.NotNil(t, cmd)
		msg, ok := cmd().(startScanMsg)
		require.True(t, ok, "/scan scans the chip's target")
		assert.Equal(t, "local", msg.cmd.conn.Name)
		runLine(m, "/scan kube")
		assert.Equal(t, screenPicker, m.screen)
		assert.Equal(t, "kube", m.start.query, "several matches: the search shows them")
		m.goHome()
		runLine(m, "/scan ssh")
		require.Equal(t, screenForm, m.screen, "one match opens its form")
		assert.Equal(t, "ssh", m.form.conn.Name)
		assert.Empty(t, fake.prompts, "cnspec's commands never reach the agent")
	})
	t.Run("results", func(t *testing.T) {
		m, _ := slashModel(t)
		runLine(m, "/results")
		assert.Contains(t, dockText(m), "no results yet")
		m.showResults(coll)
		m.closeDetails()
		runLine(m, "/results")
		assert.NotZero(t, shownResults(m))
	})
	t.Run("mql", func(t *testing.T) {
		m, _ := slashModel(t)
		ran := fakeShell(t, m)
		runLine(m, "/mql")
		assert.True(t, m.agent.mql)
		runLine(m, "/mql")
		assert.False(t, m.agent.mql)
		m.setTarget(command{conn: connector(t, "local")})
		runLine(m, "/mql users { name }")
		assert.True(t, m.agent.mql)
		assert.Equal(t, []string{"users { name }"}, *ran)
	})
	t.Run("connect", func(t *testing.T) {
		m, _ := slashModel(t)
		fakeShell(t, m)
		runLine(m, "/connect") // the menu, on the chip's target: this computer
		require.NotNil(t, m.shell.active)
		assert.Equal(t, "local", m.shell.active.cmd.conn.Name)
		assert.Equal(t, screenConn, m.screen)
		assert.NotNil(t, m.shell.active.session, "it connects for its details")
		assert.True(t, m.shell.active.local)
		m.Update(key("esc"))
		runLine(m, "/connect") // again: the menu
		assert.Equal(t, 1, m.shell.opened, "one connection")
	})
	t.Run("agent", func(t *testing.T) {
		m, _ := slashModel(t)
		m.agent.found = append(m.agent.found, agent.Found{Spec: agent.Spec{ID: "other", Name: "Other Agent"}})
		runLine(m, "/agent")
		require.Equal(t, screenAgents, m.screen, "/agent opens the agents panel")
		m.Update(key("esc"))
		runLine(m, "/agent oth")
		assert.Equal(t, "Other Agent", m.agent.current().Name)
		assert.Contains(t, dockText(m), "now using Other Agent")
		runLine(m, "/agent nope")
		assert.Contains(t, dockText(m), `no agent "nope"`)
	})
	for _, name := range []string{"/new"} {
		t.Run(name, func(t *testing.T) {
			m, fake := slashModel(t)
			runLine(m, "hello")
			require.Eventually(t, func() bool { return m.agent.session != nil }, time.Second, time.Millisecond)
			m.agent.commands = []acp.AvailableCommand{{Name: "review"}}
			runLine(m, name)
			assert.Nil(t, m.agent.session)
			assert.Empty(t, m.agent.entries)
			assert.Empty(t, m.agent.commands)
			assert.Len(t, fake.prompts, 1)
		})
	}
	t.Run("stop", func(t *testing.T) {
		m, _ := slashModel(t)
		runLine(m, "/stop")
		assert.Contains(t, dockText(m), "nothing runs")
	})
	t.Run("expand and collapse", func(t *testing.T) {
		m, _ := slashModel(t)
		runLine(m, "/expand")
		assert.True(t, m.agent.expanded)
		runLine(m, "/collapse")
		assert.False(t, m.agent.expanded)
	})
	t.Run("permissions", func(t *testing.T) {
		m, _ := slashModel(t)
		viper.Set("permissions.deny", []string{"http.get", "socket"})
		t.Cleanup(func() { viper.Set("permissions.deny", nil) })
		runLine(m, "/permissions")
		unwrapped := func() string { return strings.Join(strings.Fields(dockText(m)), " ") }
		text := unwrapped()
		assert.Contains(t, text, "the agent's queries that use command, powershell, vsphere.host.command, esxi.command run commands: each waits for your approval")
		assert.Contains(t, text, "permissions.deny in your config: http.get, socket")
		assert.Contains(t, text, "they run without asking (auto mode")
		runLine(m, "/mode approve")
		runLine(m, "/permissions")
		assert.Contains(t, unwrapped(), "each waits for your approval (approve mode)")
	})
	t.Run("help", func(t *testing.T) {
		m, _ := slashModel(t)
		runLine(m, "/help")
		for _, c := range localCommands {
			assert.Contains(t, dockText(m), "/"+c.name)
		}
		assert.Contains(t, dockText(m), "ctrl+t")
	})
	t.Run("quit", func(t *testing.T) {
		m, _ := slashModel(t)
		m.agent.input = "/quit"
		_, cmd := m.Update(key("enter"))
		require.NotNil(t, cmd)
		assert.IsType(t, tea.QuitMsg{}, cmd())
	})
}

// slowAgent answers initialize only once it is told to.
type slowAgent struct {
	fakeAgent
	answer chan struct{}
	closed atomic.Bool
}

func (s *slowAgent) Initialize(ctx context.Context, r acp.InitializeRequest) (acp.InitializeResponse, error) {
	<-s.answer
	return s.fakeAgent.Initialize(ctx, r)
}

func (s *slowAgent) Close() error { s.closed.Store(true); return nil }

// Switching agents while one starts gives that start up: the next question
// goes to the new agent only.
func TestSwitchWhileStarting(t *testing.T) {
	m, second := agentModel(t)
	a := m.agent
	first := &slowAgent{answer: make(chan struct{})}
	a.found = []agent.Found{{Spec: agent.Spec{ID: "one", Name: "One"}}, {Spec: agent.Spec{ID: "two", Name: "Two"}}}
	open := a.open
	a.open = func(f agent.Found, dir string, sink agent.Sink) (agent.Agent, error) {
		if f.ID == "one" {
			first.sink = sink
			return first, nil
		}
		return open(f, dir, sink)
	}
	start := a.ask("for one")
	ctxDone := make(chan tea.Msg, 1)
	go func() { ctxDone <- start() }()
	m.slash("/agent two")
	next := a.ask("for two")
	require.NotNil(t, next)
	select { // the start was cancelled: it ends though the agent never answers
	case msg := <-ctxDone:
		assert.Nil(t, a.ready(msg.(agentReadyMsg)))
	case <-time.After(5 * time.Second):
		t.Fatal("the first start still runs")
	}
	close(first.answer)
	assert.Nil(t, a.session)
	assert.True(t, a.starting, "the second start goes on")
	assert.Equal(t, "for two", a.pending)

	// a session that was ready just before the switch is closed
	late, err := agent.Start(context.Background(), func(agent.Found, string, agent.Sink) (agent.Agent, error) { return first, nil },
		a.found[0], t.TempDir(), agent.StdioServer{})
	require.NoError(t, err)
	first.closed.Store(false)
	assert.Nil(t, a.ready(agentReadyMsg{session: late, start: a.starts - 1}))
	assert.True(t, first.closed.Load())
	assert.Nil(t, a.session)

	pump(t, m, next)
	require.NotNil(t, a.session)
	assert.Equal(t, "two", a.session.Agent.ID)
	assert.Empty(t, first.prompts)
	require.Len(t, second.prompts, 1)
	assert.Contains(t, second.prompts[0], "for two")
}

func TestUnknownCommand(t *testing.T) {
	m, fake := slashModel(t)
	runLine(m, "/foo bar")
	assert.Contains(t, dockText(m), unknownCommand)
	assert.Empty(t, fake.prompts)
	assert.Nil(t, m.agent.session, "nothing started the agent")
	assert.Empty(t, m.agent.input)
}

func TestAgentCommands(t *testing.T) {
	m, fake := slashModel(t)
	runLine(m, "hello")
	require.Eventually(t, func() bool { return m.agent.session != nil }, time.Second, time.Millisecond)
	m.agent.busy = false
	m.agent.update(acp.SessionUpdate{AvailableCommandsUpdate: &acp.SessionAvailableCommandsUpdate{AvailableCommands: []acp.AvailableCommand{
		{Name: "review", Description: "Review the code. Then more."},
		{Name: "compact", Description: "Compact the conversation", Input: &acp.AvailableCommandInput{Unstructured: &acp.UnstructuredCommandInput{Hint: "<instructions>"}}},
		{Name: "help", Description: "the agent's help, shadowed by cnspec's"},
	}}})
	m.agent.input = "/"
	m.agent.menuSel = 0
	all := cmdNames(m.agent.menuItems())
	assert.Equal(t, 1, strings.Count(strings.Join(all, " "), "help"), "cnspec's /help shadows the agent's")
	assert.Equal(t, []string{"review", "compact"}, all[len(all)-2:])
	m.agent.input = "/re"
	view := ansi.Strip(m.View())
	assert.Contains(t, view, " the agent's", "the agent's group is labeled")
	assert.Contains(t, view, "/review")
	m.agent.input = "/"

	typeText(m, "rev")
	items := m.agent.menuItems()
	require.Equal(t, []string{"review"}, cmdNames(items))
	assert.Equal(t, "Review the code", items[0].desc)
	_, cmd := m.Update(key("enter"))
	pump(t, m, cmd)
	require.Eventually(t, func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.prompts) == 2
	}, time.Second, time.Millisecond)
	assert.Equal(t, "/review", fake.prompts[1], "sent as the prompt, as ACP specifies")

	// one that takes input is completed, then sent with its arguments
	m.agent.busy = false
	m.agent.input = "/comp"
	m.agent.menuSel = 0
	m.Update(key("enter"))
	assert.Equal(t, "/compact ", m.agent.input)
	typeText(m, "keep the findings")
	_, cmd = m.Update(key("enter"))
	pump(t, m, cmd)
	require.Eventually(t, func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.prompts) == 3
	}, time.Second, time.Millisecond)
	assert.Equal(t, "/compact keep the findings", fake.prompts[2])
}

func TestSlashMenuTap(t *testing.T) {
	m, _ := slashModel(t)
	typeText(m, "/expa")
	cmd := tap(t, m, "menu:0")
	drive(m, cmd)
	assert.True(t, m.agent.expanded)
	assert.Empty(t, m.agent.input)

	typeText(m, "/perm")
	drive(m, tap(t, m, "menu:0"))
	assert.Contains(t, dockText(m), "the agent's queries that use command")
}

func TestSlashMenuSizes(t *testing.T) {
	for _, sz := range append([][2]int{{140, 45}}, phoneSizes...) {
		w, h := sz[0], sz[1]
		for _, expanded := range []bool{false, true} {
			m, _ := slashModel(t)
			m.Update(tea.WindowSizeMsg{Width: w, Height: h})
			m.agent.expanded = expanded
			typeText(m, "/")
			view := m.View()
			checkStack(t, "slash menu", m)
			plain := ansi.Strip(view)
			assert.Contains(t, plain, "/scan", "%dx%d", w, h)
			assert.Contains(t, plain, "/", "%dx%d", w, h)
			// the selection scrolls into view
			for range localCommands {
				m.Update(key("down"))
			}
			assert.Contains(t, ansi.Strip(m.View()), "/quit", "%dx%d expanded=%v", w, h, expanded)
			checkStack(t, "slash menu end", m)
		}
	}
}
