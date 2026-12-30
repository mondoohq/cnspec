// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"go.mondoo.com/cnspec/cli/launcher/forms"
)

// The actions more than one screen offers, each in one place: quit, scan
// again, and starting a scan while one runs.

// quit quits cnspec, every way the user can: ctrl+c and /quit. When
// something would be lost (a running scan, an edited form, the agent's
// answer) it asks first; a second ctrl+c while it asks quits anyway.
func (m *model) quit() tea.Cmd {
	var lost []string
	if m.scanning() {
		lost = append(lost, "the scan of "+targetLabel(m.scan.cmd)+" stops")
	}
	if m.screen == screenForm && m.form != nil && m.form.dirty() {
		lost = append(lost, "the "+titleOf(m.form.conn)+" form is lost")
	} else if m.draft != nil {
		lost = append(lost, "the draft of the "+titleOf(m.draft.conn)+" form is lost")
	}
	if m.agent.busy {
		lost = append(lost, "the agent's answer stops")
	}
	if len(lost) == 0 || m.quitAsked {
		return tea.Quit
	}
	m.quitAsked = true
	// the question shows in the dock: leave the screens without one
	switch m.screen {
	case screenForm:
		if m.form.dirty() {
			m.draft = m.form // Cancel keeps it: the form opens with it again
		}
		m.screen = m.formFrom
	case screenAgents:
		m.closeAgents()
	case screenLogin:
		m.closeLogin()
	}
	m.confirm("Quit cnspec? "+strings.Join(lost, ", ")+".", "Quit", tea.Quit)
	return nil
}

// scanAgain opens the form of the run on screen again, filled in with the
// values it ran with (secrets left out): the results, the scan screen or a
// run's output.
func (m *model) scanAgain() tea.Cmd {
	var (
		conn    forms.Connector
		values  map[string]string
		mode    string
		bundles []string
	)
	switch {
	case m.screen == screenOutput && m.scanByID(m.output.id) != nil:
		s := m.scanByID(m.output.id)
		conn, values, mode = s.conn, s.values, s.Mode
	case m.scan != nil:
		c := m.scan.cmd
		conn, values, mode, bundles = c.conn, c.values, c.mode, c.bundles
	default:
		return nil
	}
	return func() tea.Msg { return openFormMsg{conn: conn, values: values, mode: mode, bundles: bundles} }
}

// replaceScan is a scan asked for while another runs: it starts once the
// user agrees to stop the running one. A form shows the question itself
// and starts it on a second ▶ Scan; elsewhere the dock asks.
func (m *model) replaceScan(cmd command) tea.Cmd {
	q := "Stop the scan of " + targetLabel(m.scan.cmd) + " and scan " + targetLabel(cmd) + "?"
	if m.screen == screenForm && m.form != nil {
		m.form.err = q + " ▶ Scan again to do it."
		m.form.replace = true
		return nil
	}
	m.confirm(q, "Stop and scan", func() tea.Msg { return startScanMsg{cmd: cmd, replace: true} })
	return nil
}

// letterKey handles a letter on a screen without an input (a scan, a
// run's output): it types into the chat, except the output's movement
// keys. It reports whether it used the key.
func (m *model) letterKey(k tea.KeyMsg) (tea.Cmd, bool) {
	if m.dockFocus || k.Type != tea.KeyRunes || k.Alt || !m.dockShown() {
		return nil, false
	}
	s := k.String()
	if m.screen == screenOutput && strings.Contains("jkgG", s) && len(s) == 1 {
		return nil, false // movement, for the output
	}
	return m.typeInDock(s), true
}

// typeInDock focuses the chat and types s into it: "/" opens the menu.
func (m *model) typeInDock(s string) tea.Cmd {
	a := m.agent
	m.dockFocus = true
	if s == "/" && a.input == "" {
		a.mql = false
	}
	a.input += s
	a.menuSel, a.menuClosed = 0, false
	return nil
}

// scanKey is s: scan the target, or scan again what is on screen.
func (m *model) scanKey() tea.Cmd {
	switch {
	case m.screen == screenScan && m.done == nil:
		return nil // it runs: ctrl+c stops it
	}
	return m.scanAgain()
}

// mqlOn switches the chat to MQL on c, or on the active connection when c
// is nil.
func (m *model) mqlOn(c *connection) tea.Cmd {
	a := m.agent
	a.mql, a.expanded, m.dockFocus = true, !small(m.frameSize()), true
	if c == nil {
		return nil
	}
	m.shell.active = c
	m.syncSession()
	return m.connectConn(c)
}

// resultsKey is r: the results of what is on screen.
func (m *model) resultsKey() tea.Cmd {
	if m.screen == screenScan && m.done != nil && m.scan.id != 0 {
		if err := m.openScan(m.scan.id); err != nil {
			m.note(err.Error())
		}
	}
	return nil
}
