// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"encoding/csv"
	"strconv"

	"go.mondoo.com/cnspec/internal/csvcell"
	"go.mondoo.com/cnspec/internal/termtext"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/reports/reportdoc"
	"go.mondoo.com/mql/utils/iox"
)

// scanCSVRow is one line of the scan CSV: one check, on one asset.
//
// One row per asset × check, rather than one per asset, because the whole
// reason to ask for CSV is a spreadsheet -- filter by status, sort by score,
// pivot by asset. An asset-shaped row would need the check results nested in a
// cell, which is the one thing CSV cannot express.
type scanCSVRow struct {
	Asset           string
	AssetMrn        string
	Platform        string
	PlatformVersion string
	Check           string
	Title           string
	Status          string
	Score           string
	Impact          string
	Message         string
	Excepted        string
	Exception       string
}

func (r scanCSVRow) toSlice() []string {
	return []string{
		r.Asset, r.AssetMrn, r.Platform, r.PlatformVersion,
		r.Check, r.Title, r.Status, r.Score, r.Impact, r.Message, r.Excepted, r.Exception,
	}
}

// csvRow prepares the cells of a row for a terminal, which shows the CSV when it
// goes to stdout, and for a spreadsheet.
func csvRow(row []string) []string {
	for i := range row {
		row[i] = termtext.Clean(row[i])
	}
	return csvcell.EscapeRow(row)
}

func scanCSVHeader() []string {
	return scanCSVRow{
		Asset:           "Asset",
		AssetMrn:        "Asset MRN",
		Platform:        "Platform",
		PlatformVersion: "Platform Version",
		Check:           "Check",
		Title:           "Title",
		Status:          "Status",
		Score:           "Score",
		Impact:          "Impact",
		Message:         "Message",
		Excepted:        "Excepted",
		Exception:       "Exception",
	}.toSlice()
}

// ConvertToCSV writes a scan report as CSV.
//
// Status uses the same vocabulary as the JSON report -- "pass", "fail",
// "error", "skip", "unscored", "disabled", "out of scope" -- because it comes
// from the same place, gatherScoreValue. A format that renamed the outcomes
// would make two exports of one scan disagree.
//
// Score is the 0-100 score, where 100 is a pass. The JSON report carries the
// inverted riskScore instead; here the score is the number a spreadsheet will
// be sorted and conditionally formatted on, and "higher is better" matches
// every other place cnspec shows a score to a person.
//
// Excepted is "true" for a check that cnspec excepts from scoring and from
// --risk-threshold, such as a check in preview, and "false" for every other
// check. Status still holds the outcome, so an excepted failure is a "fail"
// row with Excepted "true": filtering on Status alone gives the rows it gave
// before. Exception says why a check is excepted -- "preview", "ignored",
// or the action of an exception from a config file -- and is empty for a
// check that is not excepted. The two columns are last so that a reader that
// indexes columns by position finds the others where they were.
func ConvertToCSV(data *policy.ReportCollection, out iox.OutputHelper) error {
	w := csv.NewWriter(out)
	if err := w.Write(scanCSVHeader()); err != nil {
		return err
	}

	// data is nil when no asset was scanned. A header-only file is the honest
	// answer: the export ran and found nothing, which a consumer can tell apart
	// from a truncated download.
	if data == nil {
		w.Flush()
		return w.Error()
	}

	// Sorted throughout, so re-running the same scan produces the same file.
	// Go randomises map iteration and these get diffed and committed.
	for _, assetMrn := range sortedKeys(data.Errors) {
		asset := data.Assets[assetMrn]
		row := scanCSVRow{
			Asset:    asset.GetName(),
			AssetMrn: assetMrn,
			Platform: asset.GetPlatform().GetName(),
			// An asset that failed to scan gets a row of its own rather than
			// being left out. Omitting it would make a failed scan and a clean
			// one look the same in a spreadsheet, which is the mistake the
			// whole reporting path is careful not to make.
			Status:  "error",
			Message: data.Errors[assetMrn],
		}
		if err := w.Write(csvRow(row.toSlice())); err != nil {
			return err
		}
	}

	var queries map[string][]*policy.Mquery
	var parentOf map[string]*policy.Mquery
	if data.Bundle != nil {
		queries = reportdoc.QueryMap(data.Bundle.ToMap())
		parentOf = variantParents(data.Bundle)
	}

	for _, assetMrn := range sortedKeys(data.Assets) {
		asset := data.Assets[assetMrn]

		report, ok := data.Reports[assetMrn]
		if !ok {
			continue // the asset error above already covers it
		}
		resolved, ok := data.ResolvedPolicies[assetMrn]
		if !ok {
			continue
		}

		// AssetChecks holds only the code ids in ReportingQueries, which is
		// what separates a check from the aggregate scores that share the same
		// map -- the asset's own score, and one per policy. Without this filter
		// the CSV would carry rows that look like checks and have no query
		// behind them. One code id can stand for several checks, and each of
		// them is a row.
		checks := reportdoc.AssetChecks(queries, resolved)
		excepted := reportdoc.AssetExceptions(data, assetMrn)
		for _, id := range sortedKeys(report.Scores) {
			score := report.Scores[id]
			for _, query := range checks[id] {
				row := scanCSVRow{
					Asset:           asset.GetName(),
					AssetMrn:        assetMrn,
					Platform:        asset.GetPlatform().GetName(),
					PlatformVersion: asset.GetPlatform().GetVersion(),
					Check:           checkIdentifier(query, parentOf, id),
					Title:           query.GetTitle(),
					Status:          gatherScoreValue(score).GetStatus(),
					Impact:          impactValue(query),
					Message:         score.MessageLine(),
				}
				exception, isExcepted := excepted[query.Mrn]
				row.Excepted = strconv.FormatBool(isExcepted)
				row.Exception = string(exception)
				if score != nil && score.Type == policy.ScoreType_Result {
					// Only a scored result has a meaningful number. Writing 0 for a
					// skipped or errored check would sort it alongside a real
					// failure.
					row.Score = strconv.FormatUint(uint64(score.Value), 10)
				}

				if err := w.Write(csvRow(row.toSlice())); err != nil {
					return err
				}
			}
		}
	}

	w.Flush()
	return w.Error()
}

// variantParents maps a variant's identifier to the check that declares it.
//
// A check written with `variants:` carries no MQL of its own; the variant that
// matches the platform is what actually runs, and its score is what the report
// records. The variant inherits the parent's title, impact and docs, so
// everything else in the row already describes the parent.
func variantParents(bundle *policy.Bundle) map[string]*policy.Mquery {
	out := map[string]*policy.Mquery{}
	add := func(queries []*policy.Mquery) {
		for _, q := range queries {
			for _, v := range q.GetVariants() {
				if mrn := v.GetMrn(); mrn != "" {
					out[mrn] = q
				}
				if uid := v.GetUid(); uid != "" {
					out[uid] = q
				}
			}
		}
	}
	add(bundle.GetQueries())
	for _, p := range bundle.GetPolicies() {
		for _, g := range p.GetGroups() {
			add(g.GetChecks())
			add(g.GetQueries())
		}
	}
	return out
}

// checkIdentifier returns the identifier a reader can act on.
//
// For a variant check this is the parent, not the variant that happened to run.
// Two reasons. The row's Title, Impact and docs already come from the parent, so
// naming the variant here would make one row describe two different objects.
// And the variant is platform-dependent: the same check is "...-debian" on one
// asset and "...-rhel" on the next, so a spreadsheet pivoted by check would
// split one check into a column per platform -- which is the main thing anyone
// exports a CSV to do.
//
// The UID is preferred over the MRN: it is what the check is called in the
// policy YAML and what compliance mappings key on. An upstream-resolved bundle
// has only MRNs, and the score's own id is the last resort.
func checkIdentifier(query *policy.Mquery, parentOf map[string]*policy.Mquery, scoreID string) string {
	if parent, ok := lookupParent(query, parentOf); ok {
		query = parent
	}
	if uid := query.GetUid(); uid != "" {
		return uid
	}
	if mrn := query.GetMrn(); mrn != "" {
		return mrn
	}
	return scoreID
}

func lookupParent(query *policy.Mquery, parentOf map[string]*policy.Mquery) (*policy.Mquery, bool) {
	if parentOf == nil {
		return nil, false
	}
	if p, ok := parentOf[query.GetMrn()]; ok && p != nil {
		return p, true
	}
	if p, ok := parentOf[query.GetUid()]; ok && p != nil {
		return p, true
	}
	return nil, false
}

// impactValue renders a check's declared impact, empty when it declares none.
// Empty rather than 0: an undeclared impact is not the lowest impact.
func impactValue(query *policy.Mquery) string {
	v := query.GetImpact().GetValue()
	if v == nil {
		return ""
	}
	return strconv.FormatInt(int64(v.GetValue()), 10)
}
