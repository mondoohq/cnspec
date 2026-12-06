// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

// termCells is a line as terminal cells: a wide rune takes two, the second
// empty.
func termCells(line string) []rune {
	var out []rune
	for _, r := range ansi.Strip(line) {
		out = append(out, r)
		for range ansi.StringWidth(string(r)) - 1 {
			out = append(out, 0)
		}
	}
	return out
}

// boxErrors checks every rounded box in a view: its ╮ at the end of its
// top line, and its right border in one column down to its ╯. A box whose
// left border is broken is drawn over or cut by the screen's end, and is
// not checked; nor is what a whole box drawn over it (a menu, a modal)
// covers.
func boxErrors(view string) []string {
	lines := strings.Split(view, "\n")
	grid := make([][]rune, len(lines))
	for i, l := range lines {
		grid[i] = termCells(l)
	}
	at := func(r, c int) rune {
		if r >= 0 && r < len(grid) && c >= 0 && c < len(grid[r]) {
			return grid[r][c]
		}
		return 0
	}
	type box struct{ top, bottom, left, right int }
	var boxes []box // their left border whole
	for r, row := range grid {
		for c, ch := range row {
			if ch != '╭' {
				continue
			}
			b := box{top: r, bottom: -1, left: c, right: -1}
			for y := r + 1; y < len(grid); y++ {
				if at(y, c) == '╰' {
					b.bottom = y
					break
				}
				if at(y, c) != '│' {
					break
				}
			}
			if b.bottom < 0 {
				continue
			}
			e := c + 1
			for e < len(row) && row[e] != '╮' && row[e] != '╭' && row[e] != '│' {
				e++
			}
			b.right = e
			boxes = append(boxes, b)
		}
	}
	whole := func(b box) bool {
		if at(b.top, b.right) != '╮' || at(b.bottom, b.right) != '╯' {
			return false
		}
		for y := b.top + 1; y < b.bottom; y++ {
			if at(y, b.right) != '│' {
				return false
			}
		}
		return true
	}
	covered := func(b box, y, x int) bool {
		for _, o := range boxes {
			if o != b && whole(o) && y >= o.top && y <= o.bottom && x >= o.left && x <= o.right &&
				(o.top >= b.top || o.bottom <= b.bottom || o.left >= b.left || o.right <= b.right) { // not a box around it
				return true
			}
		}
		return false
	}
	var errs []string
	for _, b := range boxes {
		if at(b.top, b.right) != '╮' {
			if !covered(b, b.top, b.right) {
				errs = append(errs, fmt.Sprintf("line %d: the box at column %d has %q, not ╮, at the end of its top line: %q",
					b.top, b.left, at(b.top, b.right), ansi.Strip(lines[b.top])))
			}
			continue
		}
		for y := b.top + 1; y <= b.bottom; y++ {
			want := '│'
			if y == b.bottom {
				want = '╯'
			}
			if got := at(y, b.right); got != want && !covered(b, y, b.right) {
				errs = append(errs, fmt.Sprintf("line %d: the box from line %d (columns %d–%d) has %q at its right border, not %q: %q",
					y, b.top, b.left, b.right, got, want, ansi.Strip(lines[y])))
			}
		}
	}
	return errs
}

// TestBoxesLineUp: on every screen and state, at every width, no line is
// wider than the terminal and every box's corners and borders line up.
func TestBoxesLineUp(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	widths := []int{49, 80, 81, 119, 120, 121, 140, 160, 199, 200, 237}
	for _, w := range widths {
		for _, h := range []int{24, 45} {
			m := detailsModel(t, w, h)
			check := func(state string) {
				t.Helper()
				view := m.View()
				name := fmt.Sprintf("%s at %d×%d", state, w, h)
				ls := strings.Split(view, "\n")
				assert.LessOrEqual(t, len(ls), h, name)
				for i, l := range ls {
					assert.LessOrEqual(t, ansi.StringWidth(l), w, "%s: line %d %q", name, i, ansi.Strip(l))
				}
				for _, e := range boxErrors(view) {
					t.Errorf("%s: %s", name, e)
				}
			}
			check("home")
			m.agent.setInput([]rune("packages { name ven"), 19)
			check("home, typing")
			m.agent.setInput(nil, 0)
			m.openDetails(mqlStep(m, 0))
			check("pane open")
			for _, frac := range []float64{0.01, 0.99} {
				m.detailFrac = frac
				check(fmt.Sprintf("pane open, splitter at %v", frac))
			}
			m.detailFrac = 0
			m.Update(key("tab"))
			check("pane focused")
			m.closeDetails()
			m.agent.setInput([]rune("/"), 1)
			check("slash menu")
			m.agent.setInput(nil, 0)
			m.openConnMenu()
			check("target menu")
			m.closeConnMenu()
			m.openPicker()
			check("picker")
			m.Update(openFormMsg{conn: connector(t, "ssh")})
			check("form")
			m.Update(key("esc"))
			m.showResults(coll)
			check("results")
			m.Update(key("up"))
			check("results, tags")
			m.Update(key("down"))
			m.Update(key("g"))
			check("results by policy")
			m.Update(key("g"))
			m.Update(key("enter"))
			check("results, a check")
			m.closeDetails()
			m.goHome()
			m.Update(tea.WindowSizeMsg{Width: w, Height: h})
		}
	}
}
