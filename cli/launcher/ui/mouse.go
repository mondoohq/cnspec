// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strconv"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Mouse support: a click selects what is under the pointer, a click on what
// is already selected opens it, and the wheel scrolls the pane under the
// pointer. Hit testing uses the same geometry the views draw with.

// hit is a tap target: columns x0 up to x1 of row y. act names what a tap
// does, with a number after a colon when it needs one ("open:3").
type hit struct {
	y, x0, x1 int
	act       string
}

// hitAt is the target at column x of row y.
func hitAt(hits []hit, x, y int) (hit, bool) {
	for _, h := range hits {
		if h.y == y && x >= h.x0 && x < h.x1 {
			return h, true
		}
	}
	return hit{}, false
}

// arg splits act into its name and number: "open:3" is open and 3.
func (h hit) arg() (string, int) {
	name, n, ok := strings.Cut(h.act, ":")
	if !ok {
		return h.act, 0
	}
	i, _ := strconv.Atoi(n)
	return name, i
}

func isClick(msg tea.MouseMsg) bool {
	return msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft
}

// wheel is -1 or 1 for a wheel step, else 0.
func wheel(msg tea.MouseMsg) int {
	if msg.Action != tea.MouseActionPress {
		return 0
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		return -1
	case tea.MouseButtonWheelDown:
		return 1
	}
	return 0
}

// mouse handles a mouse event in the catalog.
func (s *startModel) mouse(msg tea.MouseMsg) tea.Cmd {
	click, step := isClick(msg), wheel(msg)
	if !click && step == 0 {
		return nil
	}
	l := s.layout()
	bodyY := lipgloss.Height(l.header) + l.gap
	if msg.Y < bodyY || msg.Y >= bodyY+l.bodyH {
		return nil
	}
	mainX := 0
	if !l.sidebarHidden {
		mainX = l.sideW + 1
		if msg.X < l.sideW {
			if !click {
				s.scrollSide(step, l)
				return nil
			}
			_, cats := s.sidebarLines(l)
			row := msg.Y - bodyY - 1
			s.focus = focusSidebar
			if row >= 0 && row < len(cats) && cats[row] >= 0 {
				s.cat, s.query = cats[row], ""
				s.refresh()
			}
			return nil
		}
	}
	if msg.X < mainX {
		return nil
	}
	if step != 0 {
		s.scroll(step, l)
		return nil
	}
	contentY := bodyY + 1
	if l.sidebarHidden {
		if msg.Y == contentY+1 { // the category chips
			line, spans := s.chips(l.innerW)
			x := msg.X - mainX - 2
			plain := ansi.Strip(line)
			switch {
			case x == 0 && strings.HasPrefix(plain, "‹"): // they scroll
				s.switchCategory(-1)
				return nil
			case x == ansi.StringWidth(plain)-1 && strings.HasSuffix(plain, "›"):
				s.switchCategory(1)
				return nil
			}
			for i, sp := range spans {
				if x >= sp[0] && x < sp[1] {
					s.cat, s.query = i, ""
					s.refresh()
				}
			}
			s.focus = focusCatalog
			return nil
		}
		if msg.Y < contentY+3 { // the search field
			s.focus = focusCatalog
			return nil
		}
		contentY += 3
	}
	x, yy := msg.X-mainX-2, msg.Y-contentY
	if x < 0 || yy < 0 {
		return nil
	}
	i := -1
	if l.cards {
		col := x / (l.cardW + 1)
		if x%(l.cardW+1) < l.cardW && col < l.cols && yy/cardH < l.rows {
			i = (s.top+yy/cardH)*l.cols + col
		}
	} else if l.tall && yy/3 < l.rows {
		i = s.top + yy/3
	} else if !l.tall && yy < l.rows {
		i = s.top + yy
	}
	if i < 0 || i >= len(s.shown) {
		return nil
	}
	if i == s.sel && s.focus == focusCatalog {
		e := s.entries[s.shown[i]]
		return openEntry(e, s.connect)
	}
	s.sel, s.focus = i, focusCatalog
	return nil
}

// selectHelp tells how to select text while the mouse is captured; it is
// the first key help to go when space is short.
var selectHelp = keyHelp{"shift+drag", "select text", 1}

// keyNames are the key labels of the key help that a tap can press.
var keyNames = map[string]tea.KeyMsg{
	"enter":     {Type: tea.KeyEnter},
	"esc":       {Type: tea.KeyEsc},
	"tab":       {Type: tea.KeyTab},
	"shift+tab": {Type: tea.KeyShiftTab},
	"space":     {Type: tea.KeySpace, Runes: []rune{' '}},
	"←":         {Type: tea.KeyLeft},
	"→":         {Type: tea.KeyRight},
	"ctrl+c":    {Type: tea.KeyCtrlC},
	"ctrl+r":    {Type: tea.KeyCtrlR},
	"ctrl+o":    {Type: tea.KeyCtrlO},
	"ctrl+e":    {Type: tea.KeyCtrlE},
	"ctrl+t":    {Type: tea.KeyCtrlT},
	"/":         {Type: tea.KeyRunes, Runes: []rune{'/'}},
}

// tappable tells whether a tap on the key help entry of label presses a
// key: one key's name or a letter, not "↑↓" or "g/G".
func tappable(label string) bool {
	_, ok := keyNames[label]
	r := []rune(label)
	return ok || len(r) == 1 && unicode.IsLetter(r[0])
}

// helpKeyAt is the key that a tap on the key help line at column x
// presses: the key of the entry under it, when that names one key.
func helpKeyAt(line string, x int) (tea.KeyMsg, bool) {
	plain := ansi.Strip(line)
	pos := 0
	for _, part := range strings.Split(plain, " · ") {
		w := ansi.StringWidth(part)
		if x >= pos && x < pos+w {
			label, _, _ := strings.Cut(strings.TrimSpace(part), " ")
			if k, ok := keyNames[label]; ok {
				return k, true
			}
			if tappable(label) {
				return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(label)}, true
			}
			return tea.KeyMsg{}, false
		}
		pos += w + 3
	}
	return tea.KeyMsg{}, false
}

// footerTap turns a tap on the last line of the screen, the key help, into
// the key it names.
func footerTap(view string, msg tea.MouseMsg) (tea.KeyMsg, bool) {
	if !isClick(msg) {
		return tea.KeyMsg{}, false
	}
	lines := strings.Split(view, "\n")
	last := len(lines) - 1
	for last > 0 && strings.TrimSpace(ansi.Strip(lines[last])) == "" {
		last--
	}
	if msg.Y != last {
		return tea.KeyMsg{}, false
	}
	return helpKeyAt(lines[last], msg.X)
}
