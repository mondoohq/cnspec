// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// The screens form one navigation stack. From the top:
//
//	the slash menu, suggestions       esc closes them
//	an ask (asks.go)                  esc says no
//	the scan form (a modal)           esc goes back to the screen under it, keeping an edited form as a draft
//	the connection menu               esc closes it
//	connect a target (the catalog)    esc clears the search, then goes back
//	                                  to where it was opened (home or the menu)
//	the chat, expanded                esc collapses it (over home)
//	the chat, focused                 esc returns the focus to the screen
//	scan output                       esc goes back to the results, or home;
//	                                  a running scan keeps running
//	results, filtered                 esc clears the filter
//	results: details                  esc goes back to the list
//	results: checks, policies         esc goes up a level
//	results: assets                   esc goes back home
//	home                              the bottom: ctrl+c quits
//
// back is the one place that knows it: the esc key, the ‹ Back taps and
// the key help all use it.

// backStep is what esc does now: its key help and the step itself.
type backStep struct {
	desc string
	do   func() tea.Cmd
}

// back is what esc does in the current state; desc is empty when there is
// nothing to go back to.
func (m *model) back() backStep {
	a := m.agent
	switch {
	case m.splash:
		return backStep{}
	case m.menuOpen() && m.dockShown():
		return backStep{"close menu", func() tea.Cmd { a.menuClosed = true; return nil }}
	case m.suggestOpen():
		return backStep{"close suggestions", func() tea.Cmd { a.sug.closed = true; return nil }}
	case a.asking() != nil && m.dockShown():
		return backStep{strings.ToLower(a.asking().no), func() tea.Cmd { return m.answerAsk(false) }}
	case m.screen == screenForm && m.form.dirty():
		return backStep{"back, keep the draft", func() tea.Cmd { m.draft = m.form; return m.closeForm() }}
	case m.screen == screenForm:
		return backStep{"back", m.closeForm}
	case m.screen == screenConn:
		return backStep{"close", func() tea.Cmd { m.closeConnMenu(); return nil }}
	case m.screen == screenPicker && m.start.query != "":
		return backStep{"clear search", func() tea.Cmd { m.start.clearSearch(); return nil }}
	case m.screen == screenPicker:
		return backStep{"back", func() tea.Cmd {
			if m.pickerFrom == screenConn {
				m.screen = screenConn
			} else {
				m.goHome()
			}
			return nil
		}}
	case m.screen == screenHome && m.details != nil && (m.paneKeys() || a.input == ""):
		p := m.details
		switch {
		case !m.paneKeys():
		case p.scan != nil && p.scan.menu != "":
			return backStep{"close menu", func() tea.Cmd { p.scan.menu = ""; return nil }}
		case p.scan != nil && p.scan.check >= 0:
			return backStep{"back", func() tea.Cmd { return m.detailsAct("scan-crumb:1") }}
		case p.filter != "":
			return backStep{"clear filter", func() tea.Cmd { p.filter = ""; return nil }}
		}
		return backStep{"close", func() tea.Cmd { m.closeDetails(); return nil }}
	case m.screen == screenHome && m.details == nil && a.input == "" && a.selected() >= 0 && !a.busy:
		return backStep{"unselect", func() tea.Cmd { a.selectStep(-1); return nil }}
	case m.screen == screenHome:
		return backStep{}
	case a.expanded && m.dockShown() && (m.dockFocus || small(m.frameSize())):
		return backStep{"collapse chat", func() tea.Cmd { a.expanded = false; return nil }}
	case m.dockFocus && m.dockShown():
		return backStep{"leave chat", func() tea.Cmd { m.dockFocus = false; return nil }}
	case m.screen == screenAgents:
		return backStep{"back", func() tea.Cmd { m.closeAgents(); return nil }}
	case m.screen == screenLogin:
		return backStep{"cancel", func() tea.Cmd { m.closeLogin(); return nil }}
	case m.screen == screenOutput:
		return backStep{"back", func() tea.Cmd { m.screen, m.dockFocus = m.output.from, false; return nil }}
	case m.screen == screenScan:
		if m.done != nil && m.scan.id != 0 {
			id := m.scan.id
			return backStep{"back to results", func() tea.Cmd { _ = m.openScan(id); return nil }}
		}
		return backStep{"back home", func() tea.Cmd {
			if m.done != nil {
				m.stopScan() // nothing more to see of it
			}
			m.goHome()
			return nil
		}}
	}
	return backStep{}
}

// dockShown tells whether the screen has the chat dock.
func (m *model) dockShown() bool {
	return m.screen == screenHome || m.screen == screenScan || m.screen == screenOutput
}

// escHelp is the key help for esc, when it does something.
// Every screen's key help has it, and with it ctrl+o while something
// waits to be opened (a form the agent proposed, a scan that finished).
func (m *model) escHelp() []keyHelp {
	var keys []keyHelp
	if b := m.back(); b.desc != "" {
		keys = append(keys, keyHelp{"esc", b.desc, 10})
	}
	if len(m.agent.offers) > 0 && m.agent.asking() == nil {
		keys = append(keys, keyHelp{"ctrl+o", map[string]string{"form": "open form", "scan": "scan", "draft": "review", "saved": "scan", "finished": "results ›"}[m.agent.offers[0].kind], 9})
	}
	return keys
}

// resume is the way back to a running scan or the last results from the
// connectors: its key help, or nothing.
func (m *model) resume() []keyHelp {
	switch {
	case m.scan != nil && m.done == nil:
		return []keyHelp{{"ctrl+r", "scan running ›", 9}}
	case m.scanByID(m.shownScan) != nil:
		return []keyHelp{{"ctrl+r", "results ›", 9}}
	}
	return nil
}

// resumeScreen goes to the running scan or the last results.
func (m *model) resumeScreen() tea.Cmd {
	switch {
	case m.scan != nil && m.done == nil:
		m.screen, m.dockFocus = screenScan, false
		return m.spinner.Tick
	case m.scanByID(m.shownScan) != nil:
		_ = m.openScan(m.shownScan)
	}
	return nil
}

// crumbTap goes where crumb i of the screen's breadcrumb names: home, or
// the scan's target, which becomes the chip's.
func (m *model) crumbTap(i int) tea.Cmd {
	switch {
	case i == 0:
		switch m.screen {
		case screenAgents:
			m.closeAgents()
		case screenLogin:
			m.closeLogin()
		}
		m.goHome()
	case i == 1 && m.screen == screenScan && m.scan.conn != nil:
		return m.openTarget(m.scan.conn)
	case i == 1 && m.screen == screenOutput:
		if s := m.scanByID(m.output.id); s != nil {
			if c := m.connByID(s.connID); c != nil {
				return m.openTarget(c)
			}
		}
	}
	return nil
}
