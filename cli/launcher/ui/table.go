// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// GitHub-flavored Markdown tables, as agents write them: aligned columns
// under a header rule, cells wrapped to fit. When the columns cannot fit
// at a readable width, as on a phone, each row becomes a record of
// "header: value" lines.

// minCell is the narrowest a column gets before the table turns into
// records; below narrowTable cells, as on a phone, a table of three or
// more columns is records too.
const (
	minCell     = 10
	narrowTable = 60
)

var mdTableRuleRe = regexp.MustCompile(`^:?-+:?$`)

type tableAlign int

const (
	alignLeft tableAlign = iota
	alignRight
	alignCenter
)

// tableCells splits a table line into its cells; a pipe in a code span or
// escaped with a backslash stays in the cell.
func tableCells(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "|")
	if strings.HasSuffix(line, "|") && !strings.HasSuffix(line, `\|`) {
		line = line[:len(line)-1]
	}
	var cells []string
	var cur strings.Builder
	code := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '\\' && i+1 < len(line) && line[i+1] == '|':
			cur.WriteByte('|')
			i++
			continue
		case c == '`':
			code = !code
		case c == '|' && !code:
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	return append(cells, strings.TrimSpace(cur.String()))
}

// table renders a table's source lines in width cells.
func table(lines []string, width int, pad string) []string {
	return renderTable(lines, width, pad, false)
}

// compactTable is a table in a step's body: no rule under the header, the
// rows right under it.
func compactTable(lines []string, width int) []string {
	return renderTable(lines, width, "", true)
}

// A table with more columns than this, or with more cells that are mostly
// filled in, shows as its source lines: every row takes the cells of the
// widest one, however short it is.
const (
	maxTableCols  = 200
	maxTableCells = 50_000
)

func renderTable(lines []string, width int, pad string, compact bool) []string {
	var rows [][]string
	var aligns []tableAlign
	header := false
	for i, l := range lines {
		cells := tableCells(l)
		if i == 1 && isRule(cells) {
			header = true
			for _, c := range cells {
				switch {
				case strings.HasPrefix(c, ":") && strings.HasSuffix(c, ":"):
					aligns = append(aligns, alignCenter)
				case strings.HasSuffix(c, ":"):
					aligns = append(aligns, alignRight)
				default:
					aligns = append(aligns, alignLeft)
				}
			}
			continue
		}
		rows = append(rows, cells)
	}
	cols, written := 0, 0
	for _, r := range rows {
		cols = max(cols, len(r))
		written += len(r)
	}
	if cols == 0 {
		return nil
	}
	if cells := cols * len(rows); cols > maxTableCols || cells > maxTableCells && cells > 2*written {
		var out []string
		for _, l := range lines {
			for _, wl := range strings.Split(ansi.Hardwrap(l, max(width, 1), true), "\n") {
				out = append(out, pad+wl)
			}
		}
		return out
	}
	for i := range rows {
		for len(rows[i]) < cols {
			rows[i] = append(rows[i], "")
		}
	}
	for len(aligns) < cols {
		aligns = append(aligns, alignLeft)
	}

	// each column as wide as its widest cell, the widest cut first
	// until the table fits
	const gap = 2
	natural := make([]int, cols)
	for _, r := range rows {
		for j, c := range r {
			natural[j] = max(natural[j], cellWidth(c))
		}
	}
	widths := append([]int(nil), natural...)
	room := width - gap*(cols-1)
	for j := range widths {
		widths[j] = min(widths[j], max(room, minCell)) // where a wider one ends up
	}
	for sum(widths) > room {
		k := 0
		for j := range widths {
			if widths[j] > widths[k] {
				k = j
			}
		}
		if widths[k] <= minCell {
			break
		}
		widths[k]--
	}
	if sum(widths) > room || (cols > 2 && width < narrowTable) {
		if compact {
			return rowLines(rows, header, width)
		}
		return records(rows, header, width, pad)
	}

	var out []string
	for i, r := range rows {
		base := mdStyle(0)
		if header && i == 0 {
			base = mdBold
		}
		cells := make([][]string, cols)
		height := 1
		for j, c := range r {
			cells[j] = wrapWords(inlineTokens(c, base), widths[j], "", "")
			height = max(height, len(cells[j]))
		}
		for k := 0; k < height; k++ {
			var line strings.Builder
			for j := range cells {
				if j > 0 {
					line.WriteString(strings.Repeat(" ", gap))
				}
				text := ""
				if k < len(cells[j]) {
					text = cells[j][k]
				}
				line.WriteString(alignCell(text, widths[j], aligns[j], j == cols-1))
			}
			out = append(out, pad+strings.TrimRight(line.String(), " "))
		}
		if header && i == 0 && !compact {
			var rule []string
			for _, w := range widths {
				rule = append(rule, strings.Repeat("─", w))
			}
			out = append(out, pad+styleBorder.Render(strings.Join(rule, strings.Repeat(" ", gap))))
		}
	}
	return out
}

// records renders each row as "header: value" lines, for a narrow screen.
func records(rows [][]string, header bool, width int, pad string) []string {
	var keys []string
	if header {
		keys, rows = rows[0], rows[1:]
	}
	var out []string
	for i, r := range rows {
		if i > 0 {
			out = append(out, "")
		}
		for j, c := range r {
			if c == "" {
				continue
			}
			if j >= len(keys) || keys[j] == "" {
				out = append(out, wrapWords(inlineTokens(c, 0), width, pad, pad+"  ")...)
				continue
			}
			toks := append(inlineTokens(keys[j]+":", mdBold), inlineTokens(c, 0)...)
			if len(toks) > 1 {
				toks[len(inlineTokens(keys[j]+":", mdBold))].space = true
			}
			out = append(out, wrapWords(toks, width-2, pad, pad+"  ")...)
		}
	}
	return out
}

// rowLines is a table too wide for its columns, in a step's body: the
// header, then a line per row, cells between dots, a long row wrapped
// under itself.
func rowLines(rows [][]string, header bool, width int) []string {
	var out []string
	for i, r := range rows {
		base := mdStyle(0)
		if header && i == 0 {
			base = mdBold
		}
		var toks []mdToken
		for j, c := range r {
			if j > 0 {
				dot := inlineTokens("·", 0)
				dot[0].space = true
				toks = append(toks, dot...)
			}
			ct := inlineTokens(c, base)
			if len(ct) > 0 && j > 0 {
				ct[0].space = true
			}
			toks = append(toks, ct...)
		}
		out = append(out, wrapWords(toks, width, "", "  ")...)
	}
	return out
}

func isRule(cells []string) bool {
	for _, c := range cells {
		if !mdTableRuleRe.MatchString(strings.TrimSpace(c)) {
			return false
		}
	}
	return len(cells) > 0
}

// cellWidth is the width of a cell as rendered, on one line.
func cellWidth(c string) int {
	w := 0
	for i, t := range inlineTokens(c, 0) {
		if i > 0 && t.space {
			w++
		}
		w += lipgloss.Width(t.text)
	}
	return w
}

func alignCell(s string, w int, a tableAlign, last bool) string {
	space := max(w-lipgloss.Width(s), 0)
	switch a {
	case alignRight:
		return strings.Repeat(" ", space) + s
	case alignCenter:
		return strings.Repeat(" ", space/2) + s + strings.Repeat(" ", space-space/2)
	}
	if last {
		return s
	}
	return s + strings.Repeat(" ", space)
}

func sum(xs []int) int {
	n := 0
	for _, x := range xs {
		n += x
	}
	return n
}
