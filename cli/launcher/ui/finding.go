// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	acp "github.com/coder/acp-go-sdk"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/reports/reportdoc"
)

// A finding is what the agent's show tool puts in the chat: a card with the
// check (or the scan's summary) and the agent's reason why it matters. It
// is a step like a query's: a tap, Details › or enter opens the pane at it.
// It never opens by itself and never takes the focus. Each call adds a card.

// findingInfo is a finding card's check and where its pane opens.
type findingInfo struct {
	view    agent.View
	check   *agent.CheckData // nil: the results
	target  string
	summary string // the scan's, for the results
}

// addFinding puts the agent's show request in the chat as a card, or says
// why it cannot.
func (m *model) addFinding(v agent.View) error {
	id := cmp.Or(v.Scan, m.shownScan)
	s := m.scanByID(id)
	if s == nil || s.Report == nil {
		return fmt.Errorf("no results yet")
	}
	sp := newScanPane(s)
	if err := (&detailPane{scan: sp}).show(v); err != nil {
		return err
	}
	v.Scan = id
	info := summarizeScan(s.Report, 0)
	f := &findingInfo{view: v, target: s.Target}
	title := "Results"
	if sp.check >= 0 {
		c := sp.checks[sp.check]
		f.check, title = &c, c.Title()
	} else {
		f.summary = info.summary
	}
	a := m.agent
	a.entries = append(a.entries, chatEntry{kind: chatFinding, text: title, ref: id, summary: v.Reason,
		status: acp.ToolCallStatusCompleted, scan: &info, find: f})
	return nil
}

// findingStep draws a finding's card:
//
//	⏺ Finding  ✗ HIGH  Do not enable the "root" account   macOS Security
//	  ⎿  root is enabled on this Mac, so … · Details ›
func findingStep(e chatEntry, n, width int) ([]string, []hit) {
	f := e.find
	act := fmt.Sprintf("step:%d", n)
	var head string
	if c := f.check; c != nil {
		head = styleStrong.Render("Finding") + "  " + outcomeStyleOf(c.Outcome).Render(checkIcon(c.Outcome)+" ")
		if label := strings.ToUpper(c.SeverityName()); c.Outcome == reportdoc.OutcomeFail && label != "" && label != "NONE" {
			head += sevStyle(label).Render(label) + "  "
		} else {
			head += outcomeStyleOf(c.Outcome).Render(c.Outcome.Label()) + "  "
		}
		head += styleStrong.Render(c.Title())
		if len(c.Policies) > 0 && width >= 60 {
			head += "   " + styleDim.Render(policyShort(c.Policies[0]))
		}
	} else {
		head = styleStrong.Render("Results") + "  " + styleDim.Render(f.target)
	}
	out := stepHead(styleOK.Render("⏺ "), head, width)
	hits := []hit{{0, 0, ansi.StringWidth(out[0]), act}}
	bw := stepBodyWidth(width)
	text := e.summary
	if f.check == nil && f.summary != "" {
		text = strings.TrimSpace(text + "\n" + styleOK.Render("✓ ") + styleDim.Render(f.summary))
	}
	// Details › stays in one piece at the end
	link := strings.ReplaceAll("Details ›", " ", " ")
	var body []string
	for _, l := range strings.Split(text+styleDim.Render(" · ")+styleAccent.Render(link), "\n") {
		body = append(body, strings.Split(ansi.Wrap(l, bw, " "), "\n")...)
	}
	for i := range body {
		body[i] = strings.ReplaceAll(body[i], " ", " ")
	}
	last := len(body) - 1
	x := stepBodyAt + ansi.StringWidth(body[last]) - len("Details ›")
	hits = append(hits, hit{len(out) + last, x, x + len("Details ›"), act})
	return append(out, stepBody(body)...), hits
}
