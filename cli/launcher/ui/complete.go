// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
)

// MQL completion: while the user types MQL, a popup above the prompt shows
// what the connected asset's providers know for the name being typed (the
// completion `cnspec shell` has, in mqlshell.Complete). ↑↓ pick, tab or
// enter put it in, esc closes it; a tap on a row puts it in. The top one
// shows as dim text after the cursor. Completion runs in a command after
// a short pause in typing, never in the update.

// completeDelay is the pause in typing before completion runs.
const completeDelay = 120 * time.Millisecond

// suggestState is the popup's state beside agentUI.
type suggestState struct {
	seq    int // the latest request; older answers are dropped
	list   []mqlshell.Suggestion
	sel    int
	forStr string // the text before the cursor they are for
	closed bool   // esc closed it, until the text changes
}

type completeTickMsg struct {
	seq  int
	text string
}

type completeMsg struct {
	seq  int
	text string
	list []mqlshell.Suggestion
}

// completeFor is the text completion works on: the input up to the cursor.
func (a *agentUI) completeFor() string {
	return string([]rune(a.input)[:a.cursor()])
}

// askComplete starts a completion after the pause, in MQL mode.
func (m *model) askComplete() tea.Cmd {
	a := m.agent
	a.sug.seq++
	a.sug.closed = false
	if arg, ok := strings.CutPrefix(a.completeFor(), "/help "); ok { // resource names, at once
		a.sug.list, a.sug.sel, a.sug.forStr = m.helpComplete(arg), 0, a.completeFor()
		return nil
	}
	if !a.mql || strings.TrimSpace(a.input) == "" || strings.HasPrefix(a.input, "/") {
		a.sug.list = nil
		return nil
	}
	seq, text := a.sug.seq, a.completeFor()
	return tea.Tick(completeDelay, func(time.Time) tea.Msg { return completeTickMsg{seq, text} })
}

// completeTick runs the completion once typing paused, off the update.
func (m *model) completeTick(msg completeTickMsg) tea.Cmd {
	a := m.agent
	c := m.shell.active
	if msg.seq != a.sug.seq || c == nil || c.session == nil {
		return nil
	}
	sess := c.session
	return func() tea.Msg {
		return completeMsg{msg.seq, msg.text, sess.Complete(msg.text)}
	}
}

func (m *model) completed(msg completeMsg) {
	a := m.agent
	if msg.seq != a.sug.seq {
		return // the user typed on
	}
	a.sug.list, a.sug.sel, a.sug.forStr = msg.list, 0, msg.text
}

// suggestOpen tells whether the popup shows.
func (m *model) suggestOpen() bool {
	a := m.agent
	return (a.mql || strings.HasPrefix(a.input, "/help ")) && m.dockFocus && m.dockShown() && !a.sug.closed && len(a.sug.list) > 0 &&
		a.sug.forStr == a.completeFor() && !m.menuOpen() && !a.sug.done()
}

// done tells whether the one suggestion is what is typed already.
func (s suggestState) done() bool {
	return len(s.list) == 1 && s.list[0].Text == mqlshell.PartialWord(s.forStr)
}

// suggestKey handles a key while the popup shows; it reports whether it
// used it.
func (m *model) suggestKey(k tea.KeyMsg) (tea.Cmd, bool) {
	if !m.suggestOpen() {
		return nil, false
	}
	a := m.agent
	switch k.String() {
	case "up":
		a.sug.sel = max(a.sug.sel-1, 0)
	case "down":
		a.sug.sel = min(a.sug.sel+1, len(a.sug.list)-1)
	case "enter":
		if a.sug.sel == 0 && mqlshell.PartialWord(a.completeFor()) == "" {
			return nil, false // nothing typed to complete, nothing chosen: enter sends, or goes on a new line
		}
		m.acceptSuggestion(a.sug.sel)
	case "tab":
		m.acceptSuggestion(a.sug.sel)
	default:
		return nil, false
	}
	return nil, true
}

// acceptSuggestion puts suggestion i in for the name being typed.
func (m *model) acceptSuggestion(i int) {
	a := m.agent
	if i < 0 || i >= len(a.sug.list) {
		return
	}
	r := []rune(a.input)
	c := a.cursor()
	word := []rune(mqlshell.PartialWord(string(r[:c])))
	ins := []rune(a.sug.list[i].Text)
	// the rest of the word after the cursor goes too: "vers|io" becomes
	// "version", not "versionio"
	end := c
	for end < len(r) && (unicode.IsLetter(r[end]) || unicode.IsDigit(r[end]) || r[end] == '_') {
		end++
	}
	nr := append(append(append([]rune{}, r[:c-len(word)]...), ins...), r[end:]...)
	a.setInput(nr, c-len(word)+len(ins))
	a.sug.list, a.sug.closed = nil, true
}

// ghost is the rest of the top suggestion, for dim text after the cursor
// at the end of the input.
func (m *model) ghost() string {
	a := m.agent
	if !m.suggestOpen() || a.cursor() != len([]rune(a.input)) {
		return ""
	}
	word := mqlshell.PartialWord(a.sug.forStr)
	s := a.sug.list[a.sug.sel].Text
	if !strings.HasPrefix(s, word) {
		return ""
	}
	return s[len(word):]
}

// suggestView draws the popup in at most rows lines, inside the dock's
// box: each row starts at the column where the word being completed
// starts, as `cnspec shell` places its popup, and moves left when the
// row would not fit. The name is plain, the description dim, the picked
// row on the accent; "3/12" says where a long list is. Hits are relative
// to its first line.
func (m *model) suggestView(w, rows int) ([]string, []hit) {
	a := m.agent
	list := a.sug.list
	top := 0
	if len(list) > rows {
		top = min(max(a.sug.sel-rows+1, 0), len(list)-rows)
	}
	nameW := 0
	descW := 0
	for _, s := range list {
		nameW = max(nameW, ansi.StringWidth(s.Text))
		descW = max(descW, ansi.StringWidth(s.Description))
	}
	inner := w - 2 // the box's padding, a cell each side
	nameW = min(nameW, inner/2)
	rowW := 1 + nameW + 1
	if descW > 0 {
		rowW += 1 + descW + 1
	}
	pos := ""
	if len(list) > rows {
		pos = fmt.Sprintf(" %d/%d ", a.sug.sel+1, len(list))
		rowW = max(rowW, nameW+2+len(pos))
	}
	rowW = min(rowW, inner)
	x := min(max(m.wordColumn(w)-1, 1), w-1-rowW) // the row's lead space sits before the word
	x = max(x, 1)
	var lines []string
	var hits []hit
	for i := top; i < min(top+rows, len(list)); i++ {
		s := list[i]
		name := ansi.Truncate(s.Text, nameW, "…")
		name += strings.Repeat(" ", nameW-ansi.StringWidth(name))
		desc := ""
		if room := rowW - nameW - 3; room > 0 && s.Description != "" {
			desc = ansi.Truncate(s.Description, room, "…")
		}
		cell := " " + name + "  " + desc
		if i == top+min(rows, len(list))-1 && pos != "" && ansi.StringWidth(cell)+len(pos) <= rowW {
			cell += strings.Repeat(" ", rowW-ansi.StringWidth(cell)-len(pos)) + pos
		}
		cell += strings.Repeat(" ", max(rowW-ansi.StringWidth(cell), 0))
		var line string
		if i == a.sug.sel {
			line = styleSelect.Render(cell)
		} else {
			nameEnd := 1 + nameW
			line = styleSuggest.Render(cell[:nameEnd]) + styleDim.Render(cell[nameEnd:])
		}
		hits = append(hits, hit{len(lines), x, x + rowW, "sugg:" + strconv.Itoa(i)})
		lines = append(lines, strings.Repeat(" ", x)+line)
	}
	return lines, hits
}

// wordColumn is the dock column where the word being completed starts on
// the prompt line, inside the box.
func (m *model) wordColumn(w int) int {
	a := m.agent
	before := []rune(a.completeFor())
	if i := strings.LastIndexByte(string(before), '\n'); i >= 0 {
		before = []rune(string(before)[i+1:])
	}
	col := len(before) - len([]rune(mqlshell.PartialWord(string(before))))
	start := inputScroll(len(before), dockRoom(w))
	if start > 0 {
		col-- // "…" stands for what scrolled off
	}
	return 3 + max(col-start, 0) // after " › ", whose space is the box's padding
}
