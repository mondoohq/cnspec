// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/policy"
)

// The form and scan screens share the look of the start and results
// screens: the badge header, a titled pane and one line of key help.

// frameSize is the screen's size; before the terminal tells it, a common
// one.
func (m *model) frameSize() (int, int) {
	if m.width == 0 || m.height == 0 {
		return 80, 24
	}
	return m.width, m.height
}

func (m *model) formScreen() string {
	w, h := m.frameSize()
	f := m.form
	subtitle := styleDim.Render(description(f.conn))
	if m.proposal != "" {
		subtitle = styleAccent.Render("Proposed: ") + m.proposal
	}
	foot := 0
	if footerShown(h) {
		foot = 1
	}
	m.formView = f.render(w, h-foot, subtitle)
	bg := m.screenBelow(m.formFrom)
	lines := overlay(bg, m.formView, w, h)

	keys := []keyHelp{{"↑↓", "field", 9}, {"tab", "next", 5}}
	switch {
	case f.cursor == f.scanButton():
		keys = append(keys, keyHelp{"enter", "scan", 10}, keyHelp{"→", "other buttons", 3})
	case f.cursor == f.connectButton():
		keys = append(keys, keyHelp{"enter", "connect", 10}, keyHelp{"←→", "other buttons", 3})
	case f.cursor == f.cancelButton():
		keys = append(keys, keyHelp{"enter", "cancel", 10}, keyHelp{"←", "other buttons", 3})
	default:
		switch {
		case len(f.options[f.cursor]) > 0 && f.typed(f.cursor):
			keys[0] = keyHelp{"↑↓", "suggestion", 8}
		case len(f.options[f.cursor]) > 0:
			keys = append(keys, keyHelp{"←→", "option", 8})
		}
		if f.fields[f.cursor].Kind == forms.KindBool {
			keys = append(keys, keyHelp{"space", "toggle", 8})
		}
		keys = append(keys, keyHelp{"enter", "next", 6})
	}
	run := "scan"
	if m.form != nil && m.form.mode != "" {
		run = strings.ToLower(modes[m.form.mode].title)
	}
	keys = append(keys, keyHelp{"ctrl+r", run, 9}, keyHelp{"ctrl+t", "connect", 4})
	keys = append(keys, m.escHelp()...)
	keys = append(keys, keyHelp{"ctrl+c", "quit", 7}, selectHelp)
	if foot == 1 {
		lines[len(lines)-1] = helpLine(keys, w, small(w, h))
	}
	return strings.Join(fit(lines, w, h), "\n")
}

func (m *model) scanScreen() string {
	w, h := m.frameSize()
	m.sizeFlags()
	return m.withDock(w, h, func(ch int) []string { return m.scanLines(w, ch, footerShown(h)) })
}

// scanLines draws the scan screen in w×h, its last line the key help when
// footer is set.
func (m *model) scanLines(w, h int, footer bool) []string {
	sw, sh := m.frameSize()
	compact := small(sw, sh)
	verb := "scanning… "
	if mode := modeOf(m.scan.cmd); mode != "scan" {
		verb = map[string]string{"vuln": "looking for vulnerabilities… ", "sbom": "listing the software… ",
			"aibom": "listing AI models and services… ", "discover": "discovering assets… "}[mode]
	}
	state, status := "Running", m.spinner.View()+" "+verb
	elapsed := time.Since(m.scan.started).Round(time.Second)
	switch {
	case m.done == nil:
		status += styleDim.Render(elapsed.String())
	case m.done.err != nil && m.scan.id == 0:
		state, status = "Failed", styleError.Render(fmt.Sprintf("scan failed: %v", m.done.err))
	default:
		state, status = "Finished", styleOK.Render("scan finished")+" "+styleDim.Render(elapsed.String())
	}
	argv := styleKey.Render(ansi.Truncate("cnspec "+strings.Join(redact(m.scan.argv), " "), w, "…"))
	hdr := m.header(w, compact, "Scan · "+state, []string{homeCrumb, titleOf(m.scan.cmd.conn), modes[modeOf(m.scan.cmd)].title, state}, argv)
	if compact && tall(sw, sh) {
		hdr = append(hdr, argv)
	}
	foot := 0
	if footer {
		foot = 1
	}
	inner := w - 4
	bodyH := max(h-len(hdr)-foot, 3)
	// the box's inner lines: the status, the bar, then the assets that fit
	room := max(bodyH-2-4, 1)
	if m.done == nil {
		room = max(room-1, 1) // the Stop button
	}
	prog := m.scan.prog.snapshot(room)
	lines := []string{status}
	if prog.ok {
		lines = append(lines, "", progressLine(prog, inner), "")
		var scores map[string]cell
		if m.done != nil {
			scores = reportScores(m.done.coll)
		}
		lines = append(lines, assetLines(prog, inner, room, scores)...)
	} else {
		lines = append(lines, "")
		for _, line := range m.scan.lines {
			lines = append(lines, styleDim.Render(ansi.Truncate(line, inner, "…")))
		}
	}
	// the buttons sit on the box's last inner line: ■ Stop while it runs,
	// then Results › and Scan again
	acts := []struct{ label, act string }{{"■ Stop", "stop"}}
	if m.done != nil {
		acts = acts[:0]
		if m.scan.id != 0 {
			acts = append(acts, struct{ label, act string }{"Results ›", "results"})
		}
		acts = append(acts, struct{ label, act string }{"Scan again", "scan-again"})
	}
	p := newPanel(inner)
	p.buttons(-1, m.done != nil, acts)
	lines = fit(lines, inner, max(bodyH-3, 0))
	lines = append(lines, p.body[0])
	m.scanStop = nil
	for _, h := range p.hits {
		m.scanStop = append(m.scanStop, hit{len(hdr) + len(lines), h.x0 + 2, h.x1 + 2, h.act})
	}
	body := fit(strings.Split(box(lines, w, bodyH, "Progress", "", "", !m.dockFocus), "\n"), w, bodyH)

	var keys []keyHelp
	if m.done == nil {
		keys = append(keys, keyHelp{"ctrl+c", "stop", 10})
	} else {
		if m.scan.id != 0 {
			keys = append(keys, keyHelp{"r", "results", 10})
		}
		keys = append(keys, keyHelp{"s", "scan again", 9})
	}
	keys = append(keys, m.escHelp()...)
	keys = append(keys, keyHelp{"tab", "next", 5})
	if m.done != nil {
		keys = append(keys, keyHelp{"ctrl+c", "quit", 4})
	}
	out := append(hdr, body...)
	if foot == 1 {
		out = append(fit(out, w, h-1), helpLine(keys, w, compact))
	}
	return fit(out, w, h)
}

// progressLine is the scan's overall bar.
func progressLine(p progressSnapshot, w int) string {
	pct := p.pct
	total := max(p.total, p.count)
	label := fmt.Sprintf(" %3.0f%%", pct*100)
	if total > 0 {
		label += styleDim.Render(fmt.Sprintf(" · %d of %d %s done", p.done, total, plural(total, "asset", "assets")))
	} else {
		label += styleDim.Render(" · discovering assets")
	}
	bw := min(max(w-ansi.StringWidth(label)-1, 8), 40)
	return ansi.Truncate(bar(pct, bw)+label, w, "…")
}

// assetLines are one row per asset: its bar while it runs, then its score;
// at most room rows, the last one saying how many more there are.
func assetLines(p progressSnapshot, w, room int, scores map[string]cell) []string {
	var out []string
	shown := p.assets
	more := p.count - len(shown)
	if more > 0 && len(shown) >= room {
		shown = shown[:max(room-1, 0)]
		more = p.count - len(shown)
	}
	nameW := 0
	for _, a := range shown {
		nameW = max(nameW, ansi.StringWidth(a.name))
	}
	nameW = min(nameW, max(w-18, 8))
	for _, a := range shown {
		name := ansi.Truncate(a.name, nameW, "…")
		name += strings.Repeat(" ", nameW-ansi.StringWidth(name))
		var mark, tail string
		switch a.state {
		case "":
			mark, tail = styleDim.Render("◌"), bar(a.percent, 10)+fmt.Sprintf(" %3.0f%%", a.percent*100)
		case "completed":
			// the stream has the grade; the report, once in, the score too
			mark, tail = styleOK.Render("✓"), "score "+styleStrong.Render(a.score)
			if g, ok := scores[a.name]; ok {
				tail = "score " + g.style.Render(g.text)
			}
		case "errored":
			mark, tail = styleWarn.Render("!"), styleWarn.Render("errored")
		default:
			mark, tail = styleDim.Render("–"), styleDim.Render("not applicable")
		}
		out = append(out, ansi.Truncate(mark+" "+name+"  "+tail, w, "…"))
	}
	if more > 0 {
		out = append(out, styleDim.Render(fmt.Sprintf("  and %d more %s", more, plural(more, "asset", "assets"))))
	}
	return out
}

// reportScores are each asset's score in the report, as the results show
// it ("69 B"), by asset name.
func reportScores(c *policy.ReportCollection) map[string]cell {
	if c == nil {
		return nil
	}
	out := map[string]cell{}
	for mrn, r := range c.Reports {
		if inv := c.Assets[mrn]; inv != nil {
			if g := gradeCell(r.Score, false); g.text != "" {
				out[clean(inv.Name)] = g
			}
		}
	}
	return out
}

// bar is a progress bar w cells wide.
func bar(frac float64, w int) string {
	n := int(frac*float64(w) + 0.5)
	n = min(max(n, 0), w)
	return styleAccent.Render(strings.Repeat("█", n)) + styleDim.Render(strings.Repeat("░", w-n))
}
