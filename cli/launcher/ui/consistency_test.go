// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/forms"
)

// Every breadcrumb starts at Home, and a tap on it goes
// there; the local target is This computer everywhere.
func TestCrumbs(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	runningScan(t, m, streamV1)
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "Home › This computer")
	assert.NotContains(t, view, "Local system")
	x, y := find(t, view, "Home ›")
	m.Update(click(x, y))
	assert.Equal(t, screenHome, m.screen)
	assert.True(t, m.scanning(), "the scan keeps running")
}

// Esc on an edited form keeps a draft, which the form opens with
// again; Cancel throws it away.
func TestFormDraft(t *testing.T) {
	m := openModal(t, 140, 45, "ssh")
	m.Update(key("admin@box"))
	assert.Contains(t, ansi.Strip(m.View()), "esc back, keep the draft")
	m.Update(key("esc"))
	require.NotNil(t, m.draft)
	m.Update(openFormMsg{conn: connector(t, "ssh")})
	assert.Equal(t, "admin@box", m.form.input.Value(), "the draft is back")
	_, cmd := m.Update(cancelFormMsg{})
	drive(m, cmd)
	assert.Nil(t, m.draft)
	m.Update(openFormMsg{conn: connector(t, "ssh")})
	assert.Empty(t, m.form.currentValues()[0])
}

// The connection menu's buttons take the selection; enter presses
// the selected one, ▶ Scan first.
func TestMenuButtons(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	fakeShell(t, m)
	connectWith(t, m, "local", nil)
	openMenu(t, m)
	assert.Equal(t, "scan", m.cmenu.acts[m.cmenu.sel])
	m.Update(key("right"))
	assert.Equal(t, "mql", m.cmenu.acts[m.cmenu.sel])
	m.Update(key("enter"))
	assert.Equal(t, screenHome, m.screen)
	assert.True(t, m.agent.mql && m.dockFocus)
}

// The wheel over the menu scrolls it; nothing else changes.
func TestMenuWheel(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 12})
	fakeShell(t, m)
	connectWith(t, m, "local", nil)
	openMenu(t, m)
	m.Update(scroll(m.cmenu.x+2, 3, true))
	m.View()
	assert.Equal(t, 0, m.cmenu.sel)
	assert.Equal(t, screenConn, m.screen)
}

// The offer of a form names it, and ctrl+o shows in the key help.
func TestOfferLine(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	m.Update(agentFormMsg{openFormMsg{conn: connector(t, "ssh"), byAgent: true}})
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "Open the Remote host (SSH) form the agent proposed ›")
	assert.Contains(t, view, "ctrl+o open form")
}

// A phone wraps a run's output and shows ‹ Back in the form.
func TestPhoneDetails(t *testing.T) {
	m := openModal(t, 49, 45, "ssh")
	x, y := find(t, m.View(), headerBack)
	_, cmd := m.Update(click(x, y))
	require.NotNil(t, cmd)
	drive(m, cmd)
	assert.Equal(t, screenHome, m.screen, "‹ Back is esc")
	assert.NotContains(t, ansi.Strip(m.View()), "(tab)")
}

// A text field's suggestions are chips; a tap on one fills it in.
func TestSuggestionChips(t *testing.T) {
	m := newModel(forms.Catalog(forms.Embedded()), Options{Pick: func(string) []string { return []string{"web1", "web2"} }})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	m.Update(openFormMsg{conn: connector(t, "ssh")})
	x, y := find(t, m.View(), " web2 ")
	m.Update(click(x+1, y))
	assert.Equal(t, "web2", m.form.input.Value())
}

// Esc from results goes back home, the chip on the target scanned.
func TestResultsBackHome(t *testing.T) {
	m, _ := agentModel(t)
	fakeScans(t, m)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	fakeShell(t, m)
	c := connectWith(t, m, "local", nil)
	cmd := m.homeAct("home-scan", 0)
	_, cmd = m.Update(cmd()) // startScanMsg
	m.Update(cmd())          // scanStartedMsg; its output never comes
	toProgress(t, m)
	endScan(t, m, doneWith(t, writeReport(t, m)))
	require.NotZero(t, shownResults(m), "the results open in the pane")
	m.Update(key("esc"))
	assert.Nil(t, m.details, "esc closes them")
	assert.Equal(t, screenHome, m.screen)
	assert.Equal(t, c, m.shell.active)
}

// Without an agent the panel offers to do it directly.
func TestNoAgentDirect(t *testing.T) {
	m := newModel(forms.Catalog(forms.Embedded()), Options{})
	m.setAgent(newAgentUI([]agent.Found{}, forms.Catalog(forms.Embedded()), "/bin/cnspec"))
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	drive(m, m.openAgents())
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "Scan a remote host ›")
	drive(m, tapText(t, m, "Scan a remote host ›", 0))
	assert.Equal(t, screenForm, m.screen)
	assert.Equal(t, "ssh", m.form.conn.Name)
}

// / opens the commands from the agents panel too.
func TestSlashFromAgents(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	drive(m, m.openAgents())
	m.Update(key("/"))
	assert.True(t, m.menuOpen())
}
