// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	acp "github.com/coder/acp-go-sdk"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/reports/reportdoc"
)

// A scan runs in the chat, as a coding agent shows a tool it runs: one
// entry that updates in place while it runs,
//
//	⏺ Scan This computer  (cnspec scan local)
//	  ⎿ ⣾ scanning… 24s · 12% · 0 of 1 asset
//	     ◌ ubuntu-box ████░░░░░░  40%
//	     ■ Stop · Details ›
//
// and one line once it is done:
//
//	✓ Scanned This computer · grade B (69) · 17 failed (3 critical) · Results ›
//
// The user keeps chatting and running MQL meanwhile. Details › opens the
// full progress screen, for scans with many assets. Only the running
// entry is drawn again on progress ticks; the rest come from the cache.

// liveAssets is how many running assets the entry shows, before "+K more".
func liveAssets(width int) int {
	if width < 60 {
		return 2
	}
	return 4
}

// scanEntryStart adds the running scan's entry to the chat.
func (m *model) scanEntryStart(run *scanRun) {
	m.scanSeq++
	run.entry = fmt.Sprintf("scan:%d", m.scanSeq)
	title := "Scan " + targetLabel(run.cmd)
	if mode := modeOf(run.cmd); mode != "scan" {
		title = modes[mode].title + " of " + targetLabel(run.cmd)
	}
	m.agent.entries = append(m.agent.entries, chatEntry{kind: chatScan, id: run.entry, text: title,
		detail: "cnspec " + strings.Join(redact(run.cmd.argv()), " ")})
}

// scanEntry is the entry of a scan, or nil once the chat dropped it.
func (m *model) scanEntry(id string) *chatEntry {
	for i := range m.agent.entries {
		if e := &m.agent.entries[i]; e.kind == chatScan && e.id == id {
			return e
		}
	}
	return nil
}

// scanEntryDone turns the running entry into its one line.
func (m *model) scanEntryDone(run *scanRun, ok bool, summary string, ref int) {
	if run == nil {
		return
	}
	e := m.scanEntry(run.entry)
	if e == nil {
		return
	}
	e.status, e.summary, e.ref = acp.ToolCallStatusCompleted, summary, ref
	if !ok {
		e.status = acp.ToolCallStatusFailed
	}
}

// liveScan draws the running scan's entry: hits are relative to its first
// line.
func (m *model) liveScan(e chatEntry, width int) ([]string, []hit) {
	run := m.scan
	if run == nil || run.entry != e.id || m.done != nil {
		return []string{styleDim.Render(ansi.Truncate("⏺ "+e.text+" · ended", width, "…"))}, nil
	}
	head := styleStrong.Render(e.text)
	if width >= 60 {
		head += styleDim.Render("  (" + e.detail + ")")
	}
	out := stepHead(styleAccent.Render("⏺ "), head, width)

	bw := stepBodyWidth(width)
	p := run.prog.snapshot(liveAssets(width) + 1)
	status := strings.TrimSpace(ansi.Strip(m.spinner.View())) + " scanning… " + elapsed(time.Since(run.started))
	if p.ok {
		total := max(p.total, p.count)
		status += fmt.Sprintf(" · %.0f%%", p.pct*100)
		if total > 0 {
			status += fmt.Sprintf(" · %d of %d %s", p.done, total, plural(total, "asset", "assets"))
		} else {
			status += " · discovering assets"
		}
	}
	body := stepText(status, width, func(s ...string) string { return strings.Join(s, " ") })
	if p.ok {
		body = append(body, assetLines(p, bw, liveAssets(width)+1, nil)...)
	}
	var hits []hit
	x := stepBodyAt
	line := ""
	for i, b := range []struct{ label, act string }{{"■ Stop", "scan-stop"}, {"Details ›", "scan-details"}} {
		if i > 0 {
			line += styleDim.Render(" · ")
			x += 3
		}
		hits = append(hits, hit{len(out) + len(body), x, x + ansi.StringWidth(b.label), b.act})
		line += styleAccent.Render(b.label)
		x += ansi.StringWidth(b.label)
	}
	body = append(body, line)
	return append(out, stepBody(body)...), hits
}

// elapsed is a running time as "24s" or "3m05s".
func elapsed(d time.Duration) string {
	s := int(d.Seconds())
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	return fmt.Sprintf("%dm%02ds", s/60, s%60)
}

// scanDone draws a finished scan's one line.
func scanDone(e chatEntry, width int) ([]string, []hit) {
	mark, st := "✓ ", styleOK
	label, act := "Results ›", fmt.Sprintf("open-scan:%d", e.ref)
	if e.status == acp.ToolCallStatusFailed {
		mark, st = "✗ ", styleWarn
		label, act = "Details ›", "scan-details"
	}
	if e.ref > 0 && strings.HasPrefix(e.summary, "output") {
		label, act = "Output ›", fmt.Sprintf("open-run:%d", e.ref)
	}
	if e.ref == 0 && e.status != acp.ToolCallStatusFailed {
		return stepHead(st.Render(mark), e.summary, width), nil
	}
	// a narrow line wraps under its text; the link stays in one piece at
	// its end
	link := strings.ReplaceAll(label, " ", "\u00a0")
	lines := stepHead(st.Render(mark), e.summary+styleDim.Render(" · ")+styleAccent.Render(link), width)
	for i := range lines {
		lines[i] = strings.ReplaceAll(lines[i], "\u00a0", " ")
	}
	last := len(lines) - 1
	x := ansi.StringWidth(lines[last]) - ansi.StringWidth(label)
	return lines, []hit{{last, x, x + ansi.StringWidth(label), act}}
}

// scanSummary sums up a finished scan for its line: "Scanned This
// computer · grade F (0) · 2 failed (2 critical)".
func scanSummary(target string, s agent.Scan) string {
	out := "Scanned " + target
	grade, failed, _ := agent.Grade(s.Report)
	if score, letter, ok := strings.Cut(grade, " "); ok {
		out += styleDim.Render(" · ") + "grade " + letter + " (" + score + ")"
	}
	crit := 0
	for _, a := range agent.Assets(s.Report) {
		for _, c := range a.Checks {
			if c.Outcome == reportdoc.OutcomeFail && c.SeverityName() == "critical" {
				crit++
			}
		}
	}
	out += styleDim.Render(" · ") + fmt.Sprintf("%d failed", failed)
	if crit > 0 {
		out += fmt.Sprintf(" (%d critical)", crit)
	}
	return out
}

// scanLogAct does a tap on a scan's entry.
func (m *model) scanLogAct(act string, n int) tea.Cmd {
	switch act {
	case "scan-stop":
		if m.scanning() {
			m.scan.cancel()
		}
	case "scan-details":
		if m.scan != nil {
			m.screen, m.dockFocus = screenScan, false
			return m.spinner.Tick
		}
		m.note("the scan's details are gone: a newer scan replaced them")
	case "open-run":
		if m.scanByID(n) != nil {
			m.openOutput(n)
		}
	}
	return nil
}
