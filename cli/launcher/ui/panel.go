// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// header is a screen's header: one line with ‹ Back and title on a small
// screen, else the badge with crumbs, the summary and a blank line.
func header(w int, compact bool, title string, crumbs []string, summary string) []string {
	if compact {
		return []string{compactHeader(w, title, true)}
	}
	return append(strings.Split(screenHeader(w, crumbs, summary), "\n"), "")
}

// homeCrumb is home in every breadcrumb: one name for it.
const homeCrumb = "Home"

// header is header() for the model's screens: it keeps the crumbs, so a
// tap on one goes there (crumbTap).
func (m *model) header(w int, compact bool, title string, crumbs []string, summary string) []string {
	m.crumbs = nil
	if !compact {
		m.crumbs = crumbs
	}
	return header(w, compact, title, crumbs, summary)
}

// crumbAt is the crumb under x on the header line y of frame, or -1: the
// header is found by its first crumb after the cnspec badge.
func crumbAt(frame string, crumbs []string, x, y int) int {
	lines := strings.Split(frame, "\n")
	if len(crumbs) == 0 || y < 0 || y >= len(lines) || y > 4 {
		return -1
	}
	line := ansi.Strip(lines[y])
	b := strings.Index(line, "cnspec ")
	if b < 0 {
		return -1
	}
	i := strings.Index(line[b:], "  "+crumbs[0])
	if i < 0 {
		return -1
	}
	pos := ansi.StringWidth(line[:b+i]) + 2
	for n, c := range crumbs {
		w := ansi.StringWidth(c)
		if x >= pos && x < pos+w {
			return n
		}
		pos += w + 3
	}
	return -1
}

// panel is the body of a screen drawn in one box, as the sign-in, agents
// and connection menu are: lines, and taps on them.
type panel struct {
	inner int // the box's inner width
	body  []string
	hits  []hit // y is a body line, x from the box's inside
	// top is where the wheel scrolled the body to: draw drops that many
	// lines from its top, at most what does not fit, and clamps it
	top *int
}

func newPanel(w int) *panel { return &panel{inner: w - 4} }

func (p *panel) add(lines ...string) { p.body = append(p.body, lines...) }

// line adds s, cut to the box.
func (p *panel) line(s string) { p.add(ansi.Truncate(s, p.inner, "…")) }

// wrap adds s wrapped to the box, each line styled and indented.
func (p *panel) wrap(s string, st func(...string) string, indent string) {
	for _, l := range strings.Split(ansi.Wrap(s, max(p.inner-len(indent), 10), " "), "\n") {
		p.add(indent + st(l))
	}
}

// tap makes columns x0 to x1 of the next line added a tap target.
func (p *panel) tap(x0, x1 int, act string) {
	p.hits = append(p.hits, hit{len(p.body), x0, x1, act})
}

// buttons adds a row of buttons, each a tap target; the first is the
// primary one when primary, and focus is the focused one, -1 for none.
func (p *panel) buttons(focus int, primary bool, bs []struct{ label, act string }) {
	var row []string
	x := 0
	for i, b := range bs {
		st, stFocus := styleButton, styleButtonFocus
		if primary && i == 0 {
			st, stFocus = stylePrimary, stylePrimaryFocus
		}
		if i == focus {
			st = stFocus
		}
		r := st.Render(b.label)
		p.tap(x, x+ansi.StringWidth(r), b.act)
		row = append(row, r)
		x += ansi.StringWidth(r) + 2
	}
	p.add(strings.Join(row, "  "))
}

// draw lays the screen out in w×h: head, the box filling what is left, and
// the key help when footer. On a short screen the box keeps its last keep
// lines (the buttons) and drops lines above them. It returns the lines and
// the taps on screen.
func (p *panel) draw(head []string, w, h int, title string, focused bool, footer, compact bool, keys []keyHelp, keep int) ([]string, []hit) {
	foot := 0
	if footer {
		foot = 1
	}
	boxH := max(h-len(head)-foot, 3)
	body, hits := p.body, p.hits
	if p.top != nil {
		*p.top = max(0, min(*p.top, len(body)-(boxH-2)))
		if n := *p.top; n > 0 {
			body, hits = body[n:], nil
			for _, ht := range p.hits {
				if ht.y >= n {
					ht.y -= n
					hits = append(hits, ht)
				}
			}
		}
	}
	if room := boxH - 2; keep > 0 && len(body) > room && room > keep {
		from, cut := len(body)-keep, len(body)-room
		body = append(body[:from-cut:from-cut], body[from:]...)
		kept := hits
		hits = nil
		for _, ht := range kept {
			switch {
			case ht.y >= from:
				ht.y -= cut
			case ht.y >= from-cut:
				continue // its line was dropped
			}
			hits = append(hits, ht)
		}
	}
	lines := append(head, strings.Split(box(body, w, boxH, title, "", "", focused), "\n")...)
	var onScreen []hit
	for _, ht := range hits {
		if ht.y < boxH-2 { // the box's border and padding come first
			onScreen = append(onScreen, hit{len(head) + 1 + ht.y, ht.x0 + 2, ht.x1 + 2, ht.act})
		}
	}
	lines = fit(lines, w, h-foot)
	if foot == 1 {
		lines = append(lines, helpLine(keys, w, compact))
	}
	return lines, onScreen
}
