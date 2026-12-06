// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"go.mondoo.com/cnspec/cli/reporter"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/reports/reportdoc"
	"go.mondoo.com/mql/cli/printer"
	"sigs.k8s.io/yaml"
)

// The results pane shows a report collection as assets → policies → checks,
// with the selected item's details beside the list.

type checkNode struct {
	title    string
	outcome  reportdoc.Outcome
	impact   int32
	query    *policy.Mquery
	score    *policy.Score
	policies []string
	asset    *assetNode
}

type policyNode struct {
	name   string
	checks []*checkNode
}

type assetNode struct {
	name, platform, err string
	score               *policy.Score
	policies            []*policyNode
	checks              []*checkNode
	report              *policy.Report
	resolved            *policy.ResolvedPolicy
	platformKeys        map[string]bool
}

const otherChecks = "Other checks"

// buildResults groups the checks that ran on each asset by the policies that
// include them, the same way the SARIF and JUnit reporters find them.
func buildResults(c *policy.ReportCollection) []*assetNode {
	queries, titles := map[string]*policy.Mquery{}, map[string][]string{}
	if c.Bundle != nil {
		bundle := c.Bundle.ToMap()
		queries, titles = reportdoc.QueryMap(bundle), reportdoc.PolicyTitlesByQuery(bundle)
	}
	mrns := map[string]bool{}
	for _, m := range []map[string]bool{keys(c.Assets), keys(c.Reports), keys(c.Errors)} {
		maps.Copy(mrns, m)
	}

	var out []*assetNode
	for _, mrn := range slices.Sorted(maps.Keys(mrns)) {
		a := &assetNode{name: mrn, err: c.Errors[mrn], report: c.Reports[mrn], resolved: c.ResolvedPolicies[mrn]}
		if inv := c.Assets[mrn]; inv != nil {
			a.name, a.platform = inv.Name, reportdoc.PlatformName(inv)
			a.platformKeys = reportdoc.PlatformRemediationKeys(inv.Platform)
		}
		out = append(out, a)
		if a.report == nil || a.resolved == nil || a.resolved.CollectorJob == nil {
			continue
		}
		a.score = a.report.Score

		byPolicy := map[string]*policyNode{}
		for _, id := range slices.Sorted(maps.Keys(a.report.Scores)) {
			q := queries[id]
			if _, ran := a.resolved.CollectorJob.ReportingQueries[id]; !ran || q == nil {
				continue
			}
			score := reportdoc.CheckRating(a.report.Scores, q.Mrn, a.report.Scores[id])
			ch := &checkNode{title: q.Title, outcome: reportdoc.OutcomeOf(score), query: q, score: score, asset: a}
			if ch.title == "" {
				ch.title = q.Mrn
			}
			ch.impact, _ = reportdoc.QueryImpact(q)
			ch.policies = titles[q.Mrn]
			a.checks = append(a.checks, ch)
			for _, name := range append([]string{}, ch.policies...) {
				addCheck(byPolicy, name, ch)
			}
			if len(ch.policies) == 0 {
				addCheck(byPolicy, otherChecks, ch)
			}
		}
		sortChecks(a.checks)
		for _, name := range slices.Sorted(maps.Keys(byPolicy)) {
			sortChecks(byPolicy[name].checks)
			a.policies = append(a.policies, byPolicy[name])
		}
	}
	return out
}

func keys[T any](m map[string]T) map[string]bool {
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}

func addCheck(byPolicy map[string]*policyNode, name string, ch *checkNode) {
	p := byPolicy[name]
	if p == nil {
		p = &policyNode{name: name}
		byPolicy[name] = p
	}
	p.checks = append(p.checks, ch)
}

// outcomeRank puts findings first.
var outcomeRank = map[reportdoc.Outcome]int{
	reportdoc.OutcomeFail: 0, reportdoc.OutcomeError: 1, reportdoc.OutcomeUnknown: 2,
	reportdoc.OutcomeUnscored: 3, reportdoc.OutcomePass: 4, reportdoc.OutcomeSkipped: 5,
}

func sortChecks(cs []*checkNode) {
	slices.SortStableFunc(cs, func(a, b *checkNode) int {
		if d := outcomeRank[a.outcome] - outcomeRank[b.outcome]; d != 0 {
			return d
		}
		if a.impact != b.impact {
			return int(b.impact - a.impact)
		}
		return strings.Compare(a.title, b.title)
	})
}

func counts(cs []*checkNode) string {
	n := map[reportdoc.Outcome]int{}
	for _, c := range cs {
		n[c.outcome]++
	}
	return fmt.Sprintf("%d failed · %d passed · %d errors · %d skipped",
		n[reportdoc.OutcomeFail], n[reportdoc.OutcomePass], n[reportdoc.OutcomeError], n[reportdoc.OutcomeSkipped])
}

var outcomeStyle = map[reportdoc.Outcome]lipgloss.Style{
	reportdoc.OutcomeFail:  styleError,
	reportdoc.OutcomeError: lipgloss.NewStyle().Foreground(lipgloss.Color("#FFAB40")),
	reportdoc.OutcomePass:  styleOK,
}

var outcomeIcon = map[reportdoc.Outcome]string{
	reportdoc.OutcomeFail: "✕", reportdoc.OutcomeError: "!", reportdoc.OutcomePass: "✓",
	reportdoc.OutcomeSkipped: "-", reportdoc.OutcomeUnscored: "·", reportdoc.OutcomeUnknown: "?",
}

func icon(o reportdoc.Outcome) string {
	s, ok := outcomeStyle[o]
	if !ok {
		s = styleDim
	}
	return s.Render(outcomeIcon[o])
}

// resultsModel navigates the tree: level 0 lists assets, 1 the policies of
// the selected asset, 2 the checks of the selected policy.
type resultsModel struct {
	coll   *policy.ReportCollection
	assets []*assetNode
	level  int
	cursor [3]int
	detail viewport.Model
	width  int
	height int
	note   string
}

func newResults(c *policy.ReportCollection) *resultsModel {
	r := &resultsModel{coll: c, assets: buildResults(c), detail: viewport.New(0, 0)}
	if len(r.assets) == 1 {
		r.level = 1
	}
	return r
}

func (r *resultsModel) asset() *assetNode {
	if len(r.assets) == 0 {
		return nil
	}
	return r.assets[r.cursor[0]]
}

func (r *resultsModel) policy() *policyNode {
	if a := r.asset(); a != nil && len(a.policies) > 0 {
		return a.policies[r.cursor[1]]
	}
	return nil
}

func (r *resultsModel) rows() int {
	switch r.level {
	case 0:
		return len(r.assets)
	case 1:
		if a := r.asset(); a != nil {
			return len(a.policies)
		}
	case 2:
		if p := r.policy(); p != nil {
			return len(p.checks)
		}
	}
	return 0
}

func (r *resultsModel) setSize(w, h int) {
	r.width, r.height = w, h
	r.detail.Width, r.detail.Height = max(w-w*2/5-3, 20), max(h-4, 3)
	r.refresh()
}

func (r *resultsModel) refresh() {
	r.detail.SetContent(lipgloss.NewStyle().Width(r.detail.Width).Render(r.detailText()))
	r.detail.GotoTop()
}

func (r *resultsModel) Update(msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	r.note = ""
	switch k.String() {
	case "up", "k":
		r.cursor[r.level] = max(r.cursor[r.level]-1, 0)
	case "down", "j":
		r.cursor[r.level] = min(r.cursor[r.level]+1, max(r.rows()-1, 0))
	case "enter", "right", "l":
		if r.level < 2 && r.rows() > 0 {
			r.level++
			r.cursor[r.level] = 0
		}
	case "left", "h", "backspace":
		if r.level > 0 {
			r.level--
		}
	case "pgdown", " ":
		r.detail.HalfPageDown()
		return nil
	case "pgup":
		r.detail.HalfPageUp()
		return nil
	case "J", "Y":
		format := map[string]string{"J": "json", "Y": "yaml"}[k.String()]
		if name, err := exportReport(r.coll, format); err != nil {
			r.note = styleError.Render(err.Error())
		} else {
			r.note = styleOK.Render("wrote " + name)
		}
		return nil
	default:
		return nil
	}
	r.refresh()
	return nil
}

func (r *resultsModel) View() string {
	listWidth := r.width * 2 / 5
	var crumbs []string
	var lines []string
	switch r.level {
	case 0:
		crumbs = []string{fmt.Sprintf("%d assets", len(r.assets))}
		for _, a := range r.assets {
			lines = append(lines, assetIcon(a)+" "+a.name)
		}
	case 1:
		a := r.asset()
		crumbs = []string{a.name}
		for _, p := range a.policies {
			lines = append(lines, policyIcon(p)+" "+p.name)
		}
	case 2:
		crumbs = []string{r.asset().name, r.policy().name}
		for _, c := range r.policy().checks {
			lines = append(lines, icon(c.outcome)+" "+c.title)
		}
	}
	height := max(r.height-4, 3)
	start := max(0, min(r.cursor[r.level]-height/2, len(lines)-height))
	var b strings.Builder
	for i := start; i < min(start+height, len(lines)); i++ {
		marker := "  "
		if i == r.cursor[r.level] {
			marker = styleAccent.Render("> ")
		}
		b.WriteString(marker + truncate(lines[i], max(listWidth-4, 10)) + "\n")
	}
	if len(lines) == 0 {
		b.WriteString(styleDim.Render("  nothing to show") + "\n")
	}
	left := lipgloss.NewStyle().Width(listWidth).Render(b.String())
	help := "↑/↓ move · enter open · ← back · pgup/pgdn scroll details · J/Y export json/yaml"
	if r.note != "" {
		help = r.note
	}
	return styleTitle.Render(strings.Join(crumbs, " › ")) + "\n\n" +
		lipgloss.JoinHorizontal(lipgloss.Top, left, " ", r.detail.View()) + "\n" + styleDim.Render(help)
}

func assetIcon(a *assetNode) string {
	if a.err != "" {
		return icon(reportdoc.OutcomeError)
	}
	return worst(a.checks)
}

func policyIcon(p *policyNode) string { return worst(p.checks) }

func worst(cs []*checkNode) string {
	if len(cs) == 0 {
		return icon(reportdoc.OutcomeUnknown)
	}
	return icon(cs[0].outcome) // checks are sorted findings first
}

func (r *resultsModel) detailText() string {
	a := r.asset()
	if a == nil {
		return "The report has no assets."
	}
	var b strings.Builder
	section := func(title, body string) {
		if body = strings.TrimSpace(body); body != "" {
			b.WriteString("\n" + styleSection.Render(strings.ToUpper(title)) + "\n" + body + "\n")
		}
	}
	switch {
	case r.level == 2 && len(r.policy().checks) > 0:
		c := r.policy().checks[r.cursor[2]]
		b.WriteString(styleTitle.Render(c.title) + "\n")
		line := icon(c.outcome) + " " + c.outcome.Label()
		if c.impact > 0 {
			line += styleDim.Render(fmt.Sprintf("  ·  impact %d (%s)", c.impact, reportdoc.RiskSeverityLabel(c.impact)))
		}
		b.WriteString(line + "\n")
		if c.score != nil && c.score.Message != "" {
			section("Error", c.score.Message)
		}
		section("Result", r.assessment(c))
		section("Description", reportdoc.QueryDescription(c.query))
		section("Audit", reportdoc.QueryAudit(c.query))
		section("Remediation", reportdoc.QueryRemediation(c.query, a.platformKeys))
		section("Policies", strings.Join(c.policies, "\n"))
		section("Query", reportdoc.QueryMql(c.query))
	case r.level == 1 || r.level == 2:
		if p := r.policy(); p != nil {
			b.WriteString(styleTitle.Render(p.name) + "\n" + counts(p.checks) + "\n")
			break
		}
		fallthrough
	default:
		b.WriteString(styleTitle.Render(a.name) + "\n")
		if a.platform != "" {
			b.WriteString(a.platform + "\n")
		}
		if a.score != nil && a.score.Type == policy.ScoreType_Result {
			fmt.Fprintf(&b, "score %d · %s\n", a.score.Value, a.score.Rating().Text())
		}
		b.WriteString(counts(a.checks) + "\n")
		section("Scan error", a.err)
	}
	return b.String()
}

// assessment is the check's result as the CLI prints it: which resources
// failed and why.
func (r *resultsModel) assessment(c *checkNode) string {
	a := c.asset
	if a.resolved == nil || a.resolved.ExecutionJob == nil || c.outcome != reportdoc.OutcomeFail {
		return ""
	}
	cb := a.resolved.GetCodeBundle(c.query)
	if cb == nil {
		return ""
	}
	as := policy.Query2Assessment(cb, a.report)
	if as == nil {
		return ""
	}
	return printer.PlainNoColorPrinter.Assessment(cb, as)
}

// exportReport writes the report as json-v2 or yaml-v2 to the current
// directory.
func exportReport(c *policy.ReportCollection, format string) (string, error) {
	rep, err := reporter.ConvertToProto(c)
	if err != nil {
		return "", err
	}
	data, err := rep.ToJSON()
	if err == nil && format == "yaml" {
		data, err = yaml.JSONToYAML(data)
	}
	if err != nil {
		return "", err
	}
	name := "cnspec-report-" + time.Now().Format("20060102-150405") + "." + format
	return name, os.WriteFile(name, data, 0o644)
}
