// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// A step in the chat (a query, a scan, a connection, the agent's tool
// calls, an error) is drawn as a coding agent draws a tool call:
//
//	● ran packages.where(name == /zoom/i) { name version
//	  format }
//	  ⎿  1 package · name, version, format · Details ›
//	     name  version        format
//	     Zoom  7.2.5 (90525)  macos
//
// The head wraps under its text, two cells in; ⎿ sits there too, and the
// body starts two cells after it, every line of it at that column. All
// step kinds go through stepHead and stepBody, so their columns cannot
// drift apart.

const (
	stepIndent = 2                  // the head's text and ⎿
	stepBodyAt = stepIndent + 1 + 2 // "  ⎿  "
)

// stepBodyWidth is the room a step's body has at width.
func stepBodyWidth(width int) int { return max(width-stepBodyAt, 8) }

// stepHead is a step's first lines: mark (two cells, e.g. "● ") and its
// head, wrapped under the head's text.
func stepHead(mark, head string, width int) []string {
	lines := strings.Split(ansi.Wrap(head, max(width-stepIndent, 8), " "), "\n")
	for i := range lines {
		if i == 0 {
			lines[i] = mark + lines[i]
		} else {
			lines[i] = strings.Repeat(" ", stepIndent) + lines[i]
		}
	}
	return lines
}

// stepBody puts a step's body lines, drawn stepBodyWidth wide, under ⎿.
func stepBody(body []string) []string {
	out := make([]string, len(body))
	for i, l := range body {
		lead := strings.Repeat(" ", stepBodyAt)
		if i == 0 {
			lead = strings.Repeat(" ", stepIndent) + styleDim.Render("⎿") + "  "
		}
		out[i] = lead + l
	}
	return out
}

// stepText wraps text for a step's body, each line in style st.
func stepText(text string, width int, render func(...string) string) []string {
	var out []string
	for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		for _, w := range strings.Split(ansi.Wrap(l, stepBodyWidth(width), " "), "\n") {
			out = append(out, render(w))
		}
	}
	return out
}
