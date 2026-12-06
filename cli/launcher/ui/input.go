// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
)

// The chat's input is a small editor: a cursor that ←→ move, word jumps
// (alt or ctrl with ←→), home/end and ctrl+a/ctrl+e, backspace and
// delete, ctrl+w and ctrl+u, and alt+enter (or ctrl+j) for a new line.
// ↑↓ recall what was sent this session (memory only) when the cursor is
// on the first or last line.

// inputState is the editor's state beside agentUI.input. The cursor
// belongs to the text it was set for: when other code sets the input, the
// cursor goes to its end.
type inputState struct {
	cur    int    // the cursor, in runes
	curFor string // the input the cursor is for
	// history is what was sent, oldest first; hist is the entry shown,
	// len(history) for none, and draft what was typed before ↑.
	history []string
	hist    int
	draft   string
	// search is what ctrl+r looks for in the history, and found the
	// entry it showed, while the input is what it showed
	search    string
	found     int
	searchFor string
}

const maxHistory = 100

// cursor is the cursor in a.input, kept valid.
func (a *agentUI) cursor() int {
	n := len([]rune(a.input))
	if a.in.curFor != a.input {
		a.in.cur, a.in.curFor = n, a.input
	}
	a.in.cur = min(max(a.in.cur, 0), n)
	return a.in.cur
}

func (a *agentUI) setInput(r []rune, cur int) {
	a.input = string(r)
	a.in.cur, a.in.curFor = cur, a.input
}

// remember keeps text in the history, and leaves it.
func (a *agentUI) remember(text string) {
	if text != "" && (len(a.in.history) == 0 || a.in.history[len(a.in.history)-1] != text) {
		a.in.history = append(a.in.history, text)
		if len(a.in.history) > maxHistory {
			a.in.history = a.in.history[1:]
		}
	}
	a.in.hist, a.in.draft = len(a.in.history), ""
}

// editInput applies an editing key to the input; it reports whether the
// key was one, and whether the text changed.
func (a *agentUI) editInput(k tea.KeyMsg) (used, changed bool) {
	r := []rune(a.input)
	c := a.cursor()
	line0 := strings.LastIndex(string(r[:c]), "\n") // the cursor's line
	lineStart := len([]rune(string(r[:c])[:line0+1]))
	lineEnd := c
	for lineEnd < len(r) && r[lineEnd] != '\n' {
		lineEnd++
	}
	set := func(nr []rune, nc int) (bool, bool) {
		a.setInput(nr, nc)
		return true, true
	}
	move := func(nc int) (bool, bool) {
		a.in.cur = min(max(nc, 0), len(r))
		return true, false
	}
	switch k.String() {
	case "left":
		return move(c - 1)
	case "right":
		return move(c + 1)
	case "alt+left", "ctrl+left", "alt+b":
		return move(wordStart(r, c))
	case "alt+right", "ctrl+right", "alt+f":
		return move(wordEnd(r, c))
	case "home", "ctrl+a":
		return move(lineStart)
	case "end":
		return move(lineEnd)
	case "backspace":
		if c == 0 {
			return true, false
		}
		return set(append(append([]rune{}, r[:c-1]...), r[c:]...), c-1)
	case "delete", "ctrl+d":
		if c == len(r) {
			return true, false
		}
		return set(append(append([]rune{}, r[:c]...), r[c+1:]...), c)
	case "ctrl+w", "alt+backspace":
		s := wordStart(r, c)
		return set(append(append([]rune{}, r[:s]...), r[c:]...), s)
	case "ctrl+u":
		return set(append([]rune{}, r[c:]...), 0)
	case "alt+enter", "ctrl+j":
		return a.insert(r, c, []rune{'\n'})
	case "up":
		if lineStart > 0 { // a line up
			prev := strings.LastIndex(string(r[:lineStart-1]), "\n")
			ps := len([]rune(string(r[:lineStart-1])[:prev+1]))
			return move(min(ps+(c-lineStart), lineStart-1))
		}
		return a.recall(-1)
	case "down":
		if lineEnd < len(r) { // a line down
			ns := lineEnd + 1
			ne := ns
			for ne < len(r) && r[ne] != '\n' {
				ne++
			}
			return move(min(ns+(c-lineStart), ne))
		}
		return a.recall(1)
	}
	switch {
	case k.Type == tea.KeyRunes && !k.Alt:
		var ins []rune
		for _, ch := range k.Runes {
			if unicode.IsPrint(ch) {
				ins = append(ins, ch)
			}
		}
		return a.insert(r, c, ins)
	case k.Type == tea.KeySpace:
		return a.insert(r, c, []rune{' '})
	}
	return false, false
}

func (a *agentUI) insert(r []rune, c int, ins []rune) (bool, bool) {
	if len(ins) == 0 {
		return true, false
	}
	nr := append(append(append([]rune{}, r[:c]...), ins...), r[c:]...)
	a.setInput(nr, c+len(ins))
	return true, true
}

// searchHistory is ctrl+r: the newest entry sent this session that holds
// what was typed, then older ones on each press, as cnspec shell's reverse
// search. It reports whether one was found.
func (a *agentUI) searchHistory() bool {
	h := &a.in
	if h.searchFor != a.input || a.input == "" { // a new search, for the input
		h.search, h.found = a.input, len(h.history)
	}
	for i := h.found - 1; i >= 0; i-- {
		if strings.Contains(strings.ToLower(h.history[i]), strings.ToLower(h.search)) {
			h.found = i
			a.setInput([]rune(h.history[i]), len([]rune(h.history[i])))
			h.searchFor = a.input
			return true
		}
	}
	return false
}

// recall shows the history entry d away from the one shown.
func (a *agentUI) recall(d int) (bool, bool) {
	h := &a.in
	if h.hist > len(h.history) || h.curFor != a.input && h.hist < len(h.history) {
		h.hist = len(h.history)
	}
	next := h.hist + d
	if next < 0 || next > len(h.history) || len(h.history) == 0 {
		return true, false
	}
	if h.hist == len(h.history) {
		h.draft = a.input
	}
	h.hist = next
	text := h.draft
	if next < len(h.history) {
		text = h.history[next]
	}
	r := []rune(text)
	a.setInput(r, len(r))
	return true, true
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }

// wordStart is where the word before c starts.
func wordStart(r []rune, c int) int {
	for c > 0 && !isWord(r[c-1]) {
		c--
	}
	for c > 0 && isWord(r[c-1]) {
		c--
	}
	return c
}

// wordEnd is where the word after c ends.
func wordEnd(r []rune, c int) int {
	for c < len(r) && !isWord(r[c]) {
		c++
	}
	for c < len(r) && isWord(r[c]) {
		c++
	}
	return c
}
