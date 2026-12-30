// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/reports/reportdoc"
	"go.mondoo.com/mql/cli/printer"
)

// findings reads the report of the last scan, or of one scan of the
// session, and the output of the session's other runs (vuln, sbom, aibom,
// discover). Its actions:
//
//   - summary: per asset its score and check counts by status and severity
//   - list: checks with filters, a page at a time, in compact rows
//   - history: the runs of this session; scan picks one for the others
//   - output: what a vuln, sbom, aibom or discover run printed
//
// query_details is one check in full, the same details a question about a
// finding sends to the agent; show puts a check (or the filtered results)
// in the user's chat as a finding, with the agent's reason.

// CheckData is a check's result on one asset: what a finding is built from.
type CheckData struct {
	Query   *policy.Mquery
	Score   *policy.Score
	Outcome reportdoc.Outcome
	Impact  int32
	// Severity is the impact, or the risk of a failure whose check has none.
	Severity     int32
	Policies     []string
	Asset        string
	AssetMrn     string
	Platform     string
	PlatformKeys map[string]bool
	Resolved     *policy.ResolvedPolicy
	Report       *policy.Report
}

// AssetData is an asset of a report and its checks.
type AssetData struct {
	Mrn, Name, Platform, Error string
	Score                      *policy.Score
	Checks                     []CheckData
}

// Scan is a scan finished in this session; its results live in memory
// only, as long as cnspec runs.
type Scan struct {
	ID        int
	Time      time.Time
	Connector string
	Target    string // what was scanned, without secrets
	// Connection is the connection the scan's target is open on, as
	// "#id name"; empty when it is not open.
	Connection string
	Report     *policy.ReportCollection
	// Mode is what ran: scan, or vuln, sbom, aibom or discover, whose
	// printed Output is kept in memory instead of a report.
	Mode   string
	Output string
}

// View is what the user's results should show: an asset, a check on it,
// and a filter of the check list.
type View struct {
	Scan               int // the session's scan; 0 is the results shown now
	AssetMrn, CheckMrn string
	Status, Severity   string // minimum severity
	Text               string
	// Reason is the agent's one or two sentences on why it matters here;
	// the finding's card in the chat shows it.
	Reason string
}

// Statuses are the check results the tool knows, as it names them.
var Statuses = map[reportdoc.Outcome]string{
	reportdoc.OutcomeFail: "failed", reportdoc.OutcomePass: "passed", reportdoc.OutcomeError: "error",
	reportdoc.OutcomeSkipped: "skipped", reportdoc.OutcomeUnscored: "unscored", reportdoc.OutcomeUnknown: "unknown",
}

// Severities are the severity names, lowest first.
var Severities = []string{"none", "low", "medium", "high", "critical"}

// SeverityRank orders severity names; unknown names rank lowest.
func SeverityRank(s string) int { return max(slices.Index(Severities, strings.ToLower(s)), 0) }

// Title is the check's title, or its MRN.
func (c CheckData) Title() string {
	if c.Query != nil && c.Query.Title != "" {
		return c.Query.Title
	}
	return c.MRN()
}

// MRN is the check's MRN.
func (c CheckData) MRN() string {
	if c.Query == nil {
		return ""
	}
	return c.Query.Mrn
}

// ID is the short name of the check: the last part of its MRN.
func (c CheckData) ID() string {
	m := c.MRN()
	return m[strings.LastIndex(m, "/")+1:]
}

// Status is the check's result, as the tool names it.
func (c CheckData) Status() string { return Statuses[c.Outcome] }

// SeverityName is the check's severity in lower case, e.g. high.
func (c CheckData) SeverityName() string {
	return strings.ToLower(reportdoc.RiskSeverityLabel(c.Severity))
}

// Assessment is the failing resources of a failed check, as text.
func (c CheckData) Assessment() string {
	if c.Resolved == nil || c.Resolved.ExecutionJob == nil || c.Outcome != reportdoc.OutcomeFail {
		return ""
	}
	cb := c.Resolved.GetCodeBundle(c.Query)
	if cb == nil {
		return ""
	}
	as := policy.Query2Assessment(cb, c.Report)
	if as == nil {
		return ""
	}
	return printer.PlainNoColorPrinter.Assessment(cb, as)
}

// Finding is the check as the agent is told about it.
func (c CheckData) Finding() Finding {
	f := Finding{
		Title: c.Title(), MRN: c.MRN(), Outcome: c.Outcome.Label(), Impact: c.Impact,
		Asset: c.Asset, Platform: c.Platform, Policies: c.Policies,
		Result:      strings.TrimSpace(c.Assessment()),
		Description: reportdoc.QueryDescription(c.Query), Audit: reportdoc.QueryAudit(c.Query),
		MQL: reportdoc.QueryMql(c.Query),
	}
	if c.Outcome == reportdoc.OutcomeFail {
		f.Severity = c.SeverityName()
	}
	if c.Score != nil {
		f.Error = c.Score.Message
	}
	var rem []string
	for _, item := range reportdoc.RemediationItems(c.Query, c.PlatformKeys) {
		d := strings.TrimSpace(item.Desc)
		if item.Id != "" && item.Id != "default" {
			d = "[" + item.Id + "]\n" + d
		}
		rem = append(rem, d)
	}
	f.Remediation = strings.Join(rem, "\n\n")
	return f
}

// Assets reads a report: its assets, and on each the checks that ran.
func Assets(coll *policy.ReportCollection) []AssetData {
	queries, titles := map[string][]*policy.Mquery{}, map[string][]string{}
	if coll.Bundle != nil {
		bundle := coll.Bundle.ToMap()
		queries, titles = reportdoc.QueryMap(bundle), reportdoc.PolicyTitlesByQuery(bundle)
	}
	mrns := map[string]bool{}
	for _, m := range []map[string]bool{setOf(coll.Assets), setOf(coll.Reports), setOf(coll.Errors)} {
		maps.Copy(mrns, m)
	}
	var out []AssetData
	for _, mrn := range slices.Sorted(maps.Keys(mrns)) {
		a := AssetData{Mrn: mrn, Name: mrn, Error: coll.Errors[mrn]}
		var keys map[string]bool
		if inv := coll.Assets[mrn]; inv != nil {
			a.Name, a.Platform, keys = inv.Name, reportdoc.PlatformName(inv), reportdoc.PlatformRemediationKeys(inv.Platform)
		}
		rep, res := coll.Reports[mrn], coll.ResolvedPolicies[mrn]
		if rep != nil {
			a.Score = rep.Score
		}
		if rep != nil && res != nil && res.CollectorJob != nil {
			// One code id can stand for several checks, and each is listed.
			checks := reportdoc.AssetChecks(queries, res)
			for _, id := range slices.Sorted(maps.Keys(rep.Scores)) {
				for _, q := range checks[id] {
					score := reportdoc.CheckRating(rep.Scores, q.Mrn, rep.Scores[id])
					c := CheckData{Query: q, Score: score, Outcome: reportdoc.OutcomeOf(score), Policies: titles[q.Mrn],
						Asset: a.Name, AssetMrn: mrn, Platform: a.Platform, PlatformKeys: keys, Resolved: res, Report: rep}
					var hasImpact bool
					c.Impact, hasImpact = reportdoc.QueryImpact(q)
					c.Severity = c.Impact
					if !hasImpact && c.Outcome == reportdoc.OutcomeFail {
						c.Severity = reportdoc.ScoreRisk(score)
					}
					a.Checks = append(a.Checks, c)
				}
			}
		}
		out = append(out, a)
	}
	return out
}

func setOf[T any](m map[string]T) map[string]bool {
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}

// worstFirst orders checks: failures, then errors, then the rest; each by
// severity, then title.
func worstFirst(a, b CheckData) int { return WorstFirst(a, b) }

// WorstFirst orders checks failed first, then errored, then the rest;
// each by severity, highest first, then by title.
func WorstFirst(a, b CheckData) int {
	rank := func(o reportdoc.Outcome) int {
		switch o {
		case reportdoc.OutcomeFail:
			return 0
		case reportdoc.OutcomeError:
			return 1
		}
		return 2
	}
	if d := rank(a.Outcome) - rank(b.Outcome); d != 0 {
		return d
	}
	if d := int(b.Severity - a.Severity); d != 0 {
		return d
	}
	return strings.Compare(a.Title(), b.Title())
}

// resultsArgs are the arguments of findings, query_details and show.
type resultsArgs struct {
	Action   string
	Scan     int
	Asset    string
	Check    string
	Status   string
	Severity string
	Query    string
	Policy   string
	Offset   int
	Limit    int
	Reason   string
}

// filter is the checks that match the arguments' filters, worst first.
func (a resultsArgs) filter(assets []AssetData) ([]CheckData, error) {
	if a.Status != "" && a.Status != "all" && !slices.Contains(slices.Collect(maps.Values(Statuses)), a.Status) {
		return nil, fmt.Errorf("status must be one of failed, passed, error, skipped, unscored, unknown or all")
	}
	if a.Severity != "" && !slices.Contains(Severities, strings.ToLower(a.Severity)) {
		return nil, fmt.Errorf("severity must be one of %s", strings.Join(Severities, ", "))
	}
	words := strings.Fields(strings.ToLower(a.Query))
	var out []CheckData
	for _, as := range assets {
		if a.Asset != "" && !matchAsset(as, a.Asset) {
			continue
		}
		for _, c := range as.Checks {
			switch {
			case a.Status != "" && a.Status != "all" && c.Status() != a.Status,
				a.Severity != "" && SeverityRank(c.SeverityName()) < SeverityRank(a.Severity),
				a.Policy != "" && !slices.ContainsFunc(c.Policies, func(p string) bool { return containsFold(p, a.Policy) }),
				!matchesAll(strings.ToLower(c.Title()+" "+c.ID()), words):
				continue
			}
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, worstFirst)
	return out, nil
}

func matchAsset(a AssetData, want string) bool {
	return a.Mrn == want || containsFold(a.Name, want)
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

func matchesAll(s string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(s, w) {
			return false
		}
	}
	return true
}

// find is the check the arguments name, by ID, MRN or words of its title;
// the worst one when several match.
func (a resultsArgs) find(assets []AssetData) (CheckData, error) {
	if a.Check == "" {
		return CheckData{}, errors.New("check is required: an id from list, an MRN or words of the title")
	}
	f := a
	f.Check, f.Query, f.Status, f.Severity, f.Policy = "", "", "", "", ""
	all, _ := f.filter(assets)
	for _, c := range all {
		if c.ID() == a.Check || c.MRN() == a.Check {
			return c, nil
		}
	}
	words := strings.Fields(strings.ToLower(a.Check))
	for _, c := range all {
		if matchesAll(strings.ToLower(c.Title()), words) {
			return c, nil
		}
	}
	return CheckData{}, fmt.Errorf("no check matches %q; list the checks to find its id", a.Check)
}

// summary is the report's assets with their scores and check counts.
func summary(assets []AssetData) string {
	type assetSummary struct {
		Asset    string         `json:"asset"`
		Platform string         `json:"platform,omitempty"`
		Score    *int           `json:"score,omitempty"`
		Rating   string         `json:"rating,omitempty"`
		Error    string         `json:"error,omitempty"`
		Failed   map[string]int `json:"failed_by_severity,omitempty"`
		Passed   map[string]int `json:"passed_by_severity,omitempty"`
		Errors   int            `json:"errors,omitempty"`
		Skipped  int            `json:"skipped,omitempty"`
		Other    int            `json:"other,omitempty"`
	}
	out := make([]assetSummary, 0, len(assets))
	for _, a := range assets {
		s := assetSummary{Asset: a.Name, Platform: a.Platform, Error: compact(a.Error, 200)}
		if a.Score != nil && a.Score.Type == policy.ScoreType_Result {
			v := int(a.Score.Value)
			s.Score, s.Rating = &v, strings.ToLower(reportdoc.RiskSeverityLabel(reportdoc.ScoreRisk(a.Score)))
		}
		for _, c := range a.Checks {
			switch c.Outcome {
			case reportdoc.OutcomeFail:
				if s.Failed == nil {
					s.Failed = map[string]int{}
				}
				s.Failed[c.SeverityName()]++
			case reportdoc.OutcomePass:
				if s.Passed == nil {
					s.Passed = map[string]int{}
				}
				s.Passed[c.SeverityName()]++
			case reportdoc.OutcomeError:
				s.Errors++
			case reportdoc.OutcomeSkipped:
				s.Skipped++
			default:
				s.Other++
			}
		}
		out = append(out, s)
	}
	return jsonText(map[string]any{"assets": out})
}

// list is a page of checks as compact rows.
func list(checks []CheckData, offset, limit int) string {
	type row struct {
		ID       string `json:"id"`
		Title    string `json:"title"`
		Severity string `json:"severity"`
		Status   string `json:"status"`
		Asset    string `json:"asset"`
	}
	offset = min(max(offset, 0), len(checks))
	end := min(offset+limit, len(checks))
	rows := make([]row, 0, end-offset)
	for _, c := range checks[offset:end] {
		rows = append(rows, row{c.ID(), c.Title(), c.SeverityName(), c.Status(), c.Asset})
	}
	res := map[string]any{"total": len(checks), "offset": offset, "checks": rows}
	if end < len(checks) {
		res["next_offset"] = end
	}
	return jsonText(res)
}

// noResults says why there are no results to read.
func noResults(host Host) error {
	if host.Scanning() {
		return errors.New("no results yet; a scan is running. Try again when it is done")
	}
	return errors.New("no results yet; no scan was started. Find a target with search and call scan")
}

var (
	scanProp = map[string]any{"type": "integer", "minimum": 0, "description": "a run id from history; the latest scan by default"}
	numProp  = func(desc string) map[string]any {
		return map[string]any{"type": "integer", "minimum": 0, "description": desc}
	}
)

// report is the report the arguments pick, or why there is none.
func report(host Host, scan int) (*policy.ReportCollection, error) {
	if scan > 0 {
		i := slices.IndexFunc(host.Scans(), func(s Scan) bool { return s.ID == scan })
		if i < 0 {
			return nil, fmt.Errorf("no run %d in this session; history lists them", scan)
		}
		s := host.Scans()[i]
		if s.Report == nil {
			return nil, fmt.Errorf("run %d is a %s run: read it with action output", scan, s.Mode)
		}
		return s.Report, nil
	}
	if c := host.Report(); c != nil {
		return c, nil
	}
	return nil, noResults(host)
}

// reportAssets are the assets of the picked report, checked against asset.
func reportAssets(host Host, a resultsArgs) ([]AssetData, error) {
	coll, err := report(host, a.Scan)
	if err != nil {
		return nil, err
	}
	assets := Assets(coll)
	if a.Asset != "" && !slices.ContainsFunc(assets, func(as AssetData) bool { return matchAsset(as, a.Asset) }) {
		return nil, fmt.Errorf("no asset matches %q; summary lists them", a.Asset)
	}
	return assets, nil
}

// outputLimit is how much of a run's output one call returns.
const outputLimit = 24 << 10

func findingsTool(host Host) Tool {
	return tool("findings",
		Info{Effect: Reads, Did: "read the results"},
		"Read this cnspec session's results. Actions: "+
			"summary (each asset's score and check counts by status and severity); "+
			"list (checks, worst first, filtered by asset, status, severity, query and policy; a page at a time); "+
			"history (the session's runs: id, mode, time, target, grade and failed checks; compare two scans by listing each); "+
			"output (what a vuln, sbom, aibom or discover run printed, from offset). query_details reads one check in full.",
		obj(map[string]any{
			"action":   enum("what to read", "summary", "list", "history", "output"),
			"scan":     scanProp,
			"asset":    str("an asset name, or part of one"),
			"status":   enum("list: only checks with this result", "failed", "passed", "error", "skipped", "all"),
			"severity": enum("list: only checks of this severity or higher", Severities...),
			"query":    str("list: words in the check title"),
			"policy":   str("list: part of a policy title"),
			"offset":   numProp("list: the first row, from next_offset; output: the first byte"),
			"limit":    numProp("list: rows per page, default 25, at most 100"),
		}, "action"),
		func(_ context.Context, a resultsArgs) (string, error) {
			a.Status, a.Severity = strings.ToLower(a.Status), strings.ToLower(a.Severity)
			switch a.Action {
			case "history":
				return history(host.Scans()), nil
			case "output":
				return output(host.Scans(), a.Scan, a.Offset)
			case "summary", "list":
			default:
				return "", fmt.Errorf("action must be summary, list, history or output")
			}
			assets, err := reportAssets(host, a)
			if err != nil {
				return "", err
			}
			if a.Action == "summary" {
				return summary(assets), nil
			}
			checks, err := a.filter(assets)
			if err != nil {
				return "", err
			}
			limit := a.Limit
			if limit <= 0 {
				limit = 25
			}
			return list(checks, a.Offset, min(limit, 100)), nil
		})
}

// output is a page of what a run printed; the latest such run when id is 0.
func output(scans []Scan, id, offset int) (string, error) {
	var s *Scan
	for j := len(scans) - 1; j >= 0; j-- {
		if (id == 0 && scans[j].Report == nil) || scans[j].ID == id {
			s = &scans[j]
			break
		}
	}
	if s == nil {
		return "", fmt.Errorf("no vuln, sbom, aibom or discover run in this session; scan with that mode runs one")
	}
	if s.Report != nil {
		return "", fmt.Errorf("run %d is a scan: read it with summary and list", s.ID)
	}
	out := s.Output
	offset = min(max(offset, 0), len(out))
	page := out[offset:]
	res := map[string]any{"id": s.ID, "mode": s.Mode, "target": s.Target, "total_bytes": len(out)}
	if len(page) > outputLimit {
		page = page[:outputLimit]
		res["next_offset"] = offset + outputLimit
	}
	res["output"] = page
	return jsonText(res), nil
}

func queryDetailsTool(host Host) Tool {
	return tool("query_details",
		Info{Effect: Reads, Did: "read the results"},
		"One check in full: description, remediation, its MQL and what failed on the asset.",
		obj(map[string]any{
			"check": str("a check id from findings list, its MRN or words of its title"),
			"scan":  scanProp,
			"asset": str("optional: the asset, when the check ran on several"),
		}, "check"),
		func(_ context.Context, a resultsArgs) (string, error) {
			assets, err := reportAssets(host, a)
			if err != nil {
				return "", err
			}
			c, err := a.find(assets)
			if err != nil {
				return "", err
			}
			return "id: " + c.ID() + "\n" + c.Finding().Details(), nil
		})
}

func showTool(host Host) Tool {
	return tool("show",
		Info{Effect: Changes, Quiet: true}, // its finding shows in the chat
		"Put a check (or filtered results) in chat as a finding, with your reason. Never tell the user to tap or click.",
		obj(map[string]any{
			"scan":     scanProp,
			"asset":    str("an asset name, or part of one"),
			"check":    str("a check id from findings, its MRN or title words"),
			"status":   enum("only checks with this result", "failed", "passed", "error", "skipped", "all"),
			"severity": enum("only checks of this severity or higher", Severities...),
			"query":    str("check title words"),
			"reason":   str("1-2 sentences: why it matters"),
		}, "reason"),
		func(_ context.Context, a resultsArgs) (string, error) {
			a.Status, a.Severity = strings.ToLower(a.Status), strings.ToLower(a.Severity)
			if strings.TrimSpace(a.Reason) == "" {
				return "", fmt.Errorf("give a reason: one or two sentences on why this matters to the user's question on this system; the finding in the chat shows it")
			}
			assets, err := reportAssets(host, a)
			if err != nil {
				return "", err
			}
			return show(host, assets, a)
		})
}

// history lists the session's scans, newest first.
func history(scans []Scan) string {
	type row struct {
		ID     int      `json:"id"`
		Mode   string   `json:"mode"`
		Time   string   `json:"time"`
		Target string   `json:"target"`
		Conn   string   `json:"connection,omitempty"`
		Assets []string `json:"assets"`
		Grade  string   `json:"grade,omitempty"`
		Failed int      `json:"failed"`
	}
	out := []row{}
	for _, s := range slices.Backward(scans) {
		mode := s.Mode
		if mode == "" {
			mode = "scan"
		}
		r := row{ID: s.ID, Mode: mode, Time: s.Time.Format(time.RFC3339), Target: s.Target, Conn: s.Connection}
		g, failed, names := Grade(s.Report)
		r.Grade, r.Failed, r.Assets = g, failed, names
		out = append(out, r)
	}
	return jsonText(map[string]any{"scans": out})
}

// Grade is a report's worst asset grade, its failed checks and its assets'
// names.
func Grade(coll *policy.ReportCollection) (grade string, failed int, names []string) {
	if coll == nil {
		return "", 0, nil
	}
	worst := -1.0
	for _, a := range Assets(coll) {
		names = append(names, a.Name)
		if a.Score != nil && a.Score.Type == policy.ScoreType_Result && (worst < 0 || float64(a.Score.Value) < worst) {
			worst, grade = float64(a.Score.Value), fmt.Sprintf("%d %s", a.Score.Value, a.Score.Rating().Letter())
		}
		for _, c := range a.Checks {
			if c.Outcome == reportdoc.OutcomeFail {
				failed++
			}
		}
	}
	return grade, failed, names
}

func show(host Host, assets []AssetData, a resultsArgs) (string, error) {
	if _, err := a.filter(nil); err != nil {
		return "", err
	}
	v := View{Scan: a.Scan, Status: a.Status, Severity: a.Severity, Text: a.Query, Reason: Clean(strings.TrimSpace(a.Reason))}
	if v.Status == "all" {
		v.Status = ""
	}
	what := "the results"
	if a.Asset != "" {
		i := slices.IndexFunc(assets, func(as AssetData) bool { return matchAsset(as, a.Asset) })
		v.AssetMrn, what = assets[i].Mrn, assets[i].Name
	}
	if a.Check != "" {
		c, err := a.find(assets)
		if err != nil {
			return "", err
		}
		f := a
		f.Asset, f.Check, f.Policy = c.AssetMrn, "", ""
		if shown, _ := f.filter(assets); !slices.ContainsFunc(shown, func(s CheckData) bool { return s.MRN() == c.MRN() }) {
			return "", fmt.Errorf("the filter hides %q; show it without the filter, or change the filter", c.Title())
		}
		v.AssetMrn, v.CheckMrn = c.AssetMrn, c.MRN()
		what = fmt.Sprintf("%q (%s, %s) on %s", c.Title(), c.Status(), c.SeverityName(), c.Asset)
	}
	if err := host.Show(v); err != nil {
		return "", err
	}
	return "cnspec shows the user " + what + " in the chat, with your reason. Do not repeat the reason or describe how to open it.", nil
}
