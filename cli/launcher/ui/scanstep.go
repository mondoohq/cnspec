// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	"maps"

	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/reports/reportdoc"
)

// A finished scan's step reads like a query's: a summary cnspec writes,
// the worst failed checks, and Details › into the pane.
//
//	⏺ Scan This computer  (cnspec scan local)
//	  ⎿  ✓ grade B (69) · 18 failed (8 high, 4 medium, …) · 53 passed · 3 policies · 1m12s · Details ›
//	     ✗ HIGH  No unapproved AI agent processes are running
//	     … 17 more ›

// scanInfo is a finished scan as its step shows it, worked out once.
type scanInfo struct {
	summary string
	prose   string         // a few sentences: what cnspec says about the scan
	top     []previewCheck // the worst failed checks
	failed  int
}

// previewCheck is a failed check in a step's preview.
type previewCheck struct{ severity, title string }

// scanPreviewRows is how many failed checks a scan's step shows.
const scanPreviewRows = 2

// summarizeScan sums a scan up in one line, as Summarize does a query:
// "grade B (69) · 18 failed (8 high, 4 medium, …) · 53 passed · 1
// errored · 3 policies · 1m12s".
func summarizeScan(coll *policy.ReportCollection, took time.Duration) scanInfo {
	var info scanInfo
	var checks []agent.CheckData
	assets := agent.Assets(coll)
	for _, a := range assets {
		checks = append(checks, a.Checks...)
	}
	count := map[reportdoc.Outcome]int{}
	bySev := map[string]int{}
	pols := map[string]bool{}
	for _, c := range checks {
		count[c.Outcome]++
		if c.Outcome == reportdoc.OutcomeFail {
			bySev[c.SeverityName()]++
		}
		for _, p := range c.Policies {
			pols[p] = true
		}
	}
	var parts []string
	if grade, _, _ := agent.Grade(coll); grade != "" {
		score, letter, _ := strings.Cut(grade, " ")
		parts = append(parts, "grade "+letter+" ("+score+")")
	}
	failed := fmt.Sprintf("%d failed", count[reportdoc.OutcomeFail])
	var sevs []string
	for _, sev := range slices.Backward(agent.Severities) {
		if n := bySev[sev]; n > 0 {
			sevs = append(sevs, fmt.Sprintf("%d %s", n, sev))
		}
	}
	if len(sevs) > 2 {
		sevs = append(sevs[:2], "…")
	}
	if len(sevs) > 0 {
		failed += " (" + strings.Join(sevs, ", ") + ")"
	}
	parts = append(parts, failed, fmt.Sprintf("%d passed", count[reportdoc.OutcomePass]))
	if n := count[reportdoc.OutcomeError]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d errored", n))
	}
	if len(assets) > 1 {
		parts = append(parts, fmt.Sprintf("%d assets", len(assets)))
	}
	if len(pols) > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", len(pols), plural(len(pols), "policy", "policies")))
	}
	if took >= time.Second {
		parts = append(parts, elapsed(took))
	}
	info.summary = strings.Join(parts, " · ")
	info.prose = scanProse(coll, checks, count, bySev)

	slices.SortStableFunc(checks, agent.WorstFirst)
	for _, c := range checks {
		if c.Outcome != reportdoc.OutcomeFail {
			break
		}
		info.failed++
		if len(info.top) < scanPreviewRows {
			info.top = append(info.top, previewCheck{strings.ToUpper(c.SeverityName()), c.Title()})
		}
	}
	return info
}

// sevStyle is a severity label's style, e.g. HIGH in orange.
func sevStyle(label string) lipgloss.Style {
	if c, ok := severityColor[strings.ToUpper(label)]; ok {
		return lipgloss.NewStyle().Bold(true).Foreground(c)
	}
	return styleDim
}

// scanStep draws a finished scan's step, entry n (absolute): its head,
// the summary with Details ›, and the worst failed checks.
func scanStep(e chatEntry, n, width int) ([]string, []hit) {
	head := styleStrong.Render(e.text)
	if width >= 60 && e.detail != "" {
		head += styleDim.Render("  (" + e.detail + ")")
	}
	out := stepHead(toolMark(e.status), head, width)
	act := fmt.Sprintf("step:%d", n)
	bw := stepBodyWidth(width)
	// the summary wraps; Details › stays in one piece at its end
	link := strings.ReplaceAll("Details ›", " ", "\u00a0")
	text := styleOK.Render("✓ ") + styleDim.Render(e.scan.summary+" · ") + styleAccent.Render(link)
	body := strings.Split(ansi.Wrap(text, bw, " "), "\n")
	for i := range body {
		body[i] = strings.ReplaceAll(body[i], "\u00a0", " ")
	}
	last := len(body) - 1
	x := stepBodyAt + ansi.StringWidth(body[last]) - len("Details ›")
	hits := []hit{{len(out) + last, x, x + len("Details ›"), act}}
	for _, c := range e.scan.top {
		sev := fmt.Sprintf("%-*s", severityWidth, c.severity)
		body = append(body, ansi.Truncate(styleWarn.Render("✗ ")+sevStyle(c.severity).Render(sev)+"  "+c.title, bw, "…"))
	}
	if more := e.scan.failed - len(e.scan.top); more > 0 {
		t := fmt.Sprintf("… %d more ›", more)
		hits = append(hits, hit{len(out) + len(body), stepBodyAt, stepBodyAt + ansi.StringWidth(t), act})
		body = append(body, styleAccent.Render(t))
	}
	return append(out, stepBody(body)...), hits
}

// detailsPointer ends the summary in the chat: the pane itself needs none.
const detailsPointer = " Details › on the scan lists every check."

// scanProse sums a scan up in a few sentences, the same every time: the
// grade, what failed by severity, where most failures are, and what to fix
// first. checks are every check of the scan.
func scanProse(coll *policy.ReportCollection, checks []agent.CheckData, count map[reportdoc.Outcome]int, bySev map[string]int) string {
	var b strings.Builder
	if grade, _, _ := agent.Grade(coll); grade != "" {
		score, letter, _ := strings.Cut(grade, " ")
		fmt.Fprintf(&b, "Grade %s (%s/100). ", letter, score)
	}
	failed := count[reportdoc.OutcomeFail]
	if failed == 0 {
		fmt.Fprintf(&b, "No check failed: %d passed", count[reportdoc.OutcomePass])
	} else {
		var sevs []string
		for _, sev := range slices.Backward(agent.Severities) {
			if n := bySev[sev]; n > 0 && sev != "none" {
				sevs = append(sevs, fmt.Sprintf("%d %s", n, sev))
			}
		}
		fmt.Fprintf(&b, "%d %s failed", failed, plural(failed, "check", "checks"))
		switch {
		case len(sevs) == 1 && failed > 1:
			fmt.Fprintf(&b, ", all %s", strings.TrimLeft(sevs[0], "0123456789 "))
		case len(sevs) == 1:
			fmt.Fprintf(&b, " (%s)", strings.TrimLeft(sevs[0], "0123456789 "))
		case len(sevs) > 1:
			fmt.Fprintf(&b, " (%s)", strings.Join(sevs, ", "))
		}
		fmt.Fprintf(&b, "; %d passed", count[reportdoc.OutcomePass])
	}
	if n := count[reportdoc.OutcomeError]; n > 0 {
		fmt.Fprintf(&b, " and %d could not run", n)
	}
	b.WriteString(".")
	if failed == 0 {
		return b.String()
	}
	// the policies with the most failures
	byPol := map[string]int{}
	for _, c := range checks {
		if c.Outcome == reportdoc.OutcomeFail {
			for _, p := range c.Policies {
				byPol[p]++
			}
		}
	}
	pols := slices.Collect(maps.Keys(byPol))
	slices.SortFunc(pols, func(a, b string) int {
		if d := byPol[b] - byPol[a]; d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	if len(pols) > 2 {
		pols = pols[:2]
	}
	for i, p := range pols {
		pols[i] = fmt.Sprintf("%s (%d)", p, byPol[p])
	}
	if len(pols) > 0 {
		fmt.Fprintf(&b, " Most failures are in %s.", strings.Join(pols, " and "))
	}
	// the worst failed checks first
	worst := slices.Clone(checks)
	slices.SortStableFunc(worst, agent.WorstFirst)
	var fix []string
	for _, c := range worst {
		if c.Outcome != reportdoc.OutcomeFail || len(fix) == 3 {
			break
		}
		fix = append(fix, fmt.Sprintf("%s (%s)", c.Title(), c.SeverityName()))
	}
	fmt.Fprintf(&b, " Fix first: %s.", strings.Join(fix, "; "))
	b.WriteString(detailsPointer)
	return b.String()
}

// tellScan writes a finished scan's summary into the chat, under its step:
// the agent writes it from what cnspec found, or cnspec does without one.
func (m *model) tellScan(id int, target string, info scanInfo) tea.Cmd {
	a := m.agent
	if a.none() {
		a.entries = append(a.entries, chatEntry{kind: chatAgent, text: info.prose})
		return nil
	}
	text := fmt.Sprintf("The scan of %s finished as scan %d: %s. %s "+
		"Write the user a short summary of it: the grade, what failed, and the two or three things to fix first. "+
		"Read more with findings if you need it; the user opens Details › on the scan for every check.", target, id, info.summary, info.prose)
	if a.busy || a.starting {
		a.queued = append(a.queued, text) // after the answer that runs
		return nil
	}
	return a.ask("[cnspec] " + text)
}
