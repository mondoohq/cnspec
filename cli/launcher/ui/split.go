// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Splitters: the border between Browse and the catalog ("side"), between
// the chat and the details pane ("details"), and the dock's top rule
// ("dock"). A drag moves one, a double-click puts it back, ctrl+arrows
// move the one in focus. Sizes are shares of the screen, so a resized
// terminal keeps them, and they last for the session only.

// splitPress is a press on a splitter, for a double-click.
type splitPress struct {
	what string
	at   time.Time
}

const doubleClick = 400 * time.Millisecond

func clampSide(w, total int) int { return min(max(w, 18), total/2) }
func clampDock(h, total int) int { return min(max(h, 6), max(total-8, 6)) }

// splitMouse handles a drag of a splitter: a press on one starts it,
// motion moves it and the release ends it. It reports whether it used the
// event; motion with no drag going is dropped here, cheaply.
func (m *model) splitMouse(msg tea.MouseMsg) bool {
	if m.drag != "" {
		switch msg.Action {
		case tea.MouseActionMotion:
			m.dragTo(msg.X, msg.Y)
		default:
			m.endDrag()
		}
		return true
	}
	if msg.Action == tea.MouseActionMotion {
		return true // only a drag wants motion
	}
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft || m.splash {
		return false
	}
	what := m.splitterAt(msg.X, msg.Y)
	if what == "" {
		return false
	}
	now := time.Now()
	if m.press.what == what && now.Sub(m.press.at) < doubleClick {
		m.press = splitPress{}
		m.resetSplit(what)
		return true
	}
	m.press = splitPress{what, now}
	m.drag = what
	m.setDragging(true)
	return true
}

// splitterAt names the splitter at x, y of the screen, or "".
func (m *model) splitterAt(x, y int) string {
	w, h := m.frameSize()
	if p := m.details; m.paneSplit() && (x == p.x0-1 || x == p.x0-2 || x == p.x0) && y >= p.y0 {
		return "details"
	}
	if m.dockShown() && m.screen != screenHome && !small(w, h) && y == m.dock.y && m.dock.h > 0 {
		if _, ok := hitAt(m.dock.hits, x, 0); !ok {
			return "dock"
		}
		return ""
	}
	switch m.screen {
	case screenPicker:
		s := m.start
		l := s.layout()
		top := lipgloss.Height(l.header) + l.gap
		if !l.sidebarHidden && y >= top && y < top+l.bodyH && x >= l.sideW-1 && x <= l.sideW+1 {
			return "side"
		}
	}
	return ""
}

// dragTo moves the splitter being dragged to x, y.
func (m *model) dragTo(x, y int) {
	_, h := m.frameSize()
	switch m.drag {
	case "details":
		w, _ := m.frameSize()
		m.detailFrac = float64(clampPane(w-x-1, w)) / float64(max(w, 1))
	case "side":
		s := m.start
		s.sideFrac = float64(clampSide(x+1, s.width)) / float64(max(s.width, 1))
	case "dock":
		foot := 0
		if footerShown(h) {
			foot = 1
		}
		size := h - foot - y // the dock from the pointer down
		a := m.agent
		switch {
		case !a.expanded && size > m.dock.h+1:
			a.expanded = true // dragging the collapsed dock up opens it
		case a.expanded && size < 5:
			a.expanded = false
			return
		}
		if a.expanded {
			m.dockFrac = float64(clampDock(size, h)) / float64(max(h, 1))
		}
	}
}

func (m *model) endDrag() {
	m.setDragging(false)
	m.drag = ""
}

func (m *model) setDragging(on bool) {
	switch m.drag {
	case "side":
		m.start.dragging = on
	}
}

// resetSplit puts a splitter back where it starts.
func (m *model) resetSplit(what string) {
	m.endDrag()
	switch what {
	case "details":
		m.detailFrac = 0
	case "side":
		m.start.sideFrac = 0
	case "dock":
		m.dockFrac = 0
	}
}

// resizeKey moves the splitter of what has the focus by a step:
// ctrl+←/→ the panes side by side, ctrl+↑/↓ the dock. It reports whether
// it used the key.
func (m *model) resizeKey(k string) bool {
	w, h := m.frameSize()
	step := map[string]int{"ctrl+left": -2, "ctrl+right": 2, "ctrl+up": 2, "ctrl+down": -2}[k]
	if step == 0 || small(w, h) {
		return false
	}
	switch {
	case k == "ctrl+up" || k == "ctrl+down":
		if !m.dockShown() || m.screen == screenHome {
			return false
		}
		a := m.agent
		if !a.expanded {
			if step > 0 {
				a.expanded = true
			}
			return true
		}
		cur := m.dock.h
		if cur+step < 5 {
			a.expanded = false
			return true
		}
		m.dockFrac = float64(clampDock(cur+step, h)) / float64(max(h, 1))
	case m.paneSplit() && m.paneFocus:
		m.detailFrac = float64(clampPane(m.paneWidth(w)-step, w)) / float64(max(w, 1))
	case m.screen == screenPicker:
		s := m.start
		l := s.layout()
		if l.sidebarHidden {
			return false
		}
		s.sideFrac = float64(clampSide(l.sideW+step, s.width)) / float64(max(s.width, 1))
	default:
		return false
	}
	return true
}
