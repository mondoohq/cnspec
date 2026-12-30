// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Every screen is a strict stack of lines, top to bottom:
//
//	header   the badge and where the user is
//	body     what is left, never less than nothing
//	dock     the chat, when there is an agent
//	footer   one line of key help, the last line
//
// No part draws into another's lines; fit cuts each to its budget. Small
// screens (phones, short terminals) get a one-line header with ‹ Back, a
// one-line dock and a footer of at most three short hints. Below
// minFooterRows the footer is left out; its taps have other targets.

// small reports a phone-sized or short screen.
func small(w, h int) bool { return w < narrowForm || h < 24 }

// tall reports a small screen with height to spare, such as a phone held
// upright: it keeps a summary line under the header and more of the dock.
func tall(w, h int) bool { return small(w, h) && h >= 40 }

// minFooterRows is the height below which the key help is left out.
const minFooterRows = 16

func footerShown(h int) bool { return h >= minFooterRows }

// fit makes lines exactly h lines of at most w cells: it cuts or pads.
func fit(lines []string, w, h int) []string {
	out := make([]string, 0, h)
	for i := range h {
		l := ""
		if i < len(lines) {
			l = lines[i]
			// a cell takes at least a byte: a line of w bytes or fewer fits
			if len(l) > w && ansi.StringWidth(l) > w {
				l = ansi.Truncate(l, w, "")
			}
		}
		out = append(out, l)
	}
	return out
}

// headerBack is the ‹ Back of a small screen's header; a tap on it does
// what esc does.
const headerBack = "‹ Back"

func headerBackX() int { return lipgloss.Width(styleBadge.Render("cnspec")) + 2 }

// compactHeader is the one-line header of a small screen: the badge, ‹ Back
// when there is somewhere to go back to, and where the user is.
func compactHeader(w int, title string, back bool) string {
	line := styleBadge.Render("cnspec") + "  "
	if back {
		line += styleAccent.Render(headerBack) + "  "
	}
	return ansi.Truncate(line+styleTitle.Render(title), w, "…")
}

// onHeaderBack reports whether x is on the ‹ Back of a compact header.
func onHeaderBack(x int) bool {
	return x >= headerBackX() && x < headerBackX()+ansi.StringWidth(headerBack)
}

// helpLine renders key help in width: all that fits, or on a small screen
// the three most important keys, in short words.
func helpLine(keys []keyHelp, w int, compact bool) string {
	if !compact {
		return fitHelp(keys, w)
	}
	// a phone's key help is for tapping: what a tap can press, the
	// actions first, never quit
	keys = slices.DeleteFunc(slices.Clone(keys), func(k keyHelp) bool {
		return k == selectHelp || k.desc == "quit" || !tappable(k.key)
	})
	for i := range keys {
		keys[i].desc = shortDesc(keys[i].desc)
	}
	for len(keys) > 3 {
		drop := 0
		for i, k := range keys {
			if k.rank < keys[drop].rank {
				drop = i
			}
		}
		keys = slices.Delete(keys, drop, drop+1)
	}
	slices.SortStableFunc(keys, func(a, b keyHelp) int {
		return map[bool]int{true: 1}[a.key == "esc"] - map[bool]int{true: 1}[b.key == "esc"]
	})
	return fitHelp(keys, w)
}

// shortDesc is a key's help in a word or two.
func shortDesc(d string) string {
	switch {
	case strings.HasPrefix(d, "back to "), d == "leave chat":
		return "back"
	case strings.HasPrefix(d, "ask "):
		return "ask"
	case strings.HasSuffix(d, " ›"):
		return d
	}
	if f := strings.Fields(d); len(f) > 1 {
		return f[0]
	}
	return d
}
