// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mergestat/timediff"
	"github.com/muesli/termenv"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	cnspecComponents "go.mondoo.com/cnspec/cli/components"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/reports/reportdoc"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/mvd"
	"go.mondoo.com/mql/utils/stringx"
)

type assetMrnName struct {
	Mrn  string
	Name string
}

type defaultReporter struct {
	*Reporter
	output io.Writer
	data   *policy.ReportCollection

	// tracks whether any section of the current asset's body (controls,
	// queries, checks, risks, vulnerabilities) has already printed content
	// since the asset header. It is used to emit exactly one blank line
	// between consecutive non-empty sections, so an asset with no checks
	// doesn't leave a double gap after its header.
	assetBodyPrinted bool

	// vv the items below will be automatically filled
	bundle *policy.PolicyBundleMap
}

func (r *defaultReporter) out(s string) {
	_, _ = r.output.Write([]byte(s))
}

// beginAssetSection separates a new asset body section from the previous one.
// The asset header (H2) already emits a trailing blank line, so the first
// section needs no leading separator; every subsequent non-empty section gets
// exactly one blank line before it. Call this immediately before a section
// emits its first content.
func (r *defaultReporter) beginAssetSection() {
	if r.assetBodyPrinted {
		r.out(NewLineCharacter)
	}
	r.assetBodyPrinted = true
}

// styled returns a termenv.Style with faint applied if faint is true.
func (r *defaultReporter) styled(s string, faint bool) termenv.Style {
	st := termenv.String(s)
	if faint {
		st = st.Faint()
	}
	return st
}

func (r *defaultReporter) print() error {
	// catch case where the scan was not successful and no bundle was fetched from server
	if r.data == nil {
		log.Debug().Msg("report does not contain any data")
		return nil
	}

	// this case can happen when we have only assets with errors, eg. where no valid policy was found
	if r.data.Bundle != nil {
		r.bundle = r.data.Bundle.ToMap()
	}

	// sort assets by name, to make it more intuitive
	i := 0
	orderedAssets := make([]assetMrnName, len(r.data.Assets))
	for assetMrn, asset := range r.data.Assets {
		orderedAssets[i] = assetMrnName{
			Mrn:  assetMrn,
			Name: asset.Name,
		}
		i++
	}
	sort.Slice(orderedAssets, func(i, j int) bool {
		return orderedAssets[i].Name < orderedAssets[j].Name
	})

	if r.Conf.printContents() {
		r.printAssetSections(orderedAssets)
	}

	r.printSummary(orderedAssets)
	return nil
}

func (r *defaultReporter) printSummary(orderedAssets []assetMrnName) {
	var (
		assetUrl         = ""
		projectId        = ""
		assetsByPlatform = make(map[string][]*inventory.Asset)
		assetsByScore    = make(map[string]int)
	)
	for _, assetMrnName := range orderedAssets {
		assetMrn := assetMrnName.Mrn
		asset := r.data.Assets[assetMrn]
		if asset.Url != "" {
			assetUrl = asset.Url
		}
		if val, ok := asset.Labels["mondoo.com/project-id"]; ok {
			projectId = val
		}
		platformName := reportdoc.PlatformName(asset)
		if platformName != "" {
			assetsByPlatform[platformName] = append(assetsByPlatform[platformName], asset)
		}
		if _, ok := r.data.Reports[assetMrn]; ok {
			assetScore := r.data.Reports[assetMrn].Score.Rating().Text()
			assetsByScore[assetScore]++
		}
	}

	if len(r.data.Errors) > 0 {
		assetsByScore[policy.ScoreRatingTextError] += len(r.data.Errors)
	}

	if len(assetsByScore) > 0 {
		assetsString := "asset"
		if len(r.data.Assets) > 1 {
			assetsString = "assets"
		}
		header := fmt.Sprintf("Scanned %d %s", len(r.data.Assets), assetsString)
		r.out(termenv.String(header + NewLineCharacter).Foreground(r.Colors.Primary).String())
	}

	// print assets by platform
	r.printAssetsByPlatform(assetsByPlatform)

	// what could not be assessed, and why
	if lines := newCoverageReport(r.data).lines(); len(lines) != 0 {
		r.out(NewLineCharacter)
		for _, line := range lines {
			r.out(termenv.String(line).Foreground(r.Colors.Disabled).String() + NewLineCharacter)
		}
	}

	// print distributions
	if len(orderedAssets) > 1 {
		r.printSummaryHeader()
		r.out(cnspecComponents.NewDistributions(assetsByScore, assetsByPlatform).View())
		r.out(NewLineCharacter)
	}

	if r.Conf.isCompact {
		r.out(NewLineCharacter)
		if !r.IsIncognito && assetUrl != "" {
			url := ""
			if len(orderedAssets) > 1 {
				// we do not have a space url, so we extract it from the asset url
				// https://app.mondoo.com/space/inventory/2JtqGyVTZULTW0uwQ5YxXW4nh6Y?spaceId=dazzling-golick-767384
				// an individual asset url wouldn't make sense here
				// when running inside cicd, we create a url for the cicd project
				spaceUrlRegexp := regexp.MustCompile(`^(http.*)/inventory/[a-zA-Z0-9-]+(\?.+)$`)
				m := spaceUrlRegexp.FindStringSubmatch(assetUrl)
				if len(m) > 0 {
					if projectId != "" {
						url = m[1] + "/cicd/jobs" + m[2] + "&projectId=" + projectId
					} else {
						url = m[1] + "/inventory" + m[2]
					}
				}

			} else {
				url = assetUrl
			}

			r.out("See more scan results and asset relationships on the Mondoo App: ")
			r.out(url + NewLineCharacter)

			// The MRN is the handle for follow-up queries against the
			// platform (resources, findings, exports). It is an internal
			// identifier, so it only prints at debug log level.
			if len(orderedAssets) == 1 && orderedAssets[0].Mrn != "" && zerolog.GlobalLevel() <= zerolog.DebugLevel {
				r.out("Asset MRN: " + orderedAssets[0].Mrn + NewLineCharacter)
			}
		}
	}
}

func (r *defaultReporter) printSummaryHeader() {
	summaryHeader := "Summary"
	summaryDivider := strings.Repeat("=", utf8.RuneCountInString(summaryHeader))
	r.out(NewLineCharacter)
	r.out(termenv.
		String(summaryHeader + NewLineCharacter + summaryDivider + NewLineCharacter).
		Foreground(r.Colors.Primary).
		String())
	r.out(NewLineCharacter)
}

func (r *defaultReporter) printAssetsByPlatform(assetsByPlatform map[string][]*inventory.Asset) {
	availablePlatforms := make([]string, 0, len(assetsByPlatform))
	for k := range assetsByPlatform {
		availablePlatforms = append(availablePlatforms, k)
	}
	sort.Strings(availablePlatforms)

	for _, platform := range availablePlatforms {
		r.out(NewLineCharacter + platform + NewLineCharacter)
		for i := range assetsByPlatform[platform] {
			assetScore := ""
			assetScoreRating := policy.ScoreRating_unrated
			if r.data.Reports[assetsByPlatform[platform][i].Mrn] != nil {
				score := r.data.Reports[assetsByPlatform[platform][i].Mrn].Score
				assetScoreRating = score.Rating()
				if assetScoreRating == policy.ScoreRating_unrated {
					// an unrated score has no risk value; its Value of 0 is not a result
					assetScore = assetScoreRating.Text() + ":"
				} else {
					assetScore = assetScoreRating.Text() + " (" + strconv.Itoa(100-int(score.Value)) + "):"
				}
			} else {
				assetScoreRating = policy.ScoreRating_error
				assetScore = string(policy.ScoreRatingTextError)
			}

			paddedAssetScore := fmt.Sprintf("%-12s", assetScore)
			scoreColor := cnspecComponents.DefaultRatingColors.Color(assetScoreRating)
			output := fmt.Sprintf("  %s  %s", termenv.String(paddedAssetScore).Foreground(scoreColor), assetsByPlatform[platform][i].Name)
			r.out(output + NewLineCharacter)
		}
	}
}

func (r *defaultReporter) printAssetSections(orderedAssets []assetMrnName) {
	if len(orderedAssets) == 0 {
		return
	}

	var queries map[string]*policy.Mquery
	var controls map[string]*policy.Control
	previewChecks := map[string]*policy.PolicyGroup{}
	if r.bundle != nil {
		queries = r.bundle.QueryMap()
		controls = r.bundle.ControlsMap()
		for _, p := range r.bundle.Policies {
			for _, g := range p.Groups {
				for _, c := range g.Checks {
					if c.Action == policy.Action_IGNORE || g.Type == policy.GroupType_IGNORED {
						previewChecks[c.Mrn] = g
					}
				}
			}
		}
	}

	for _, assetMrnName := range orderedAssets {
		assetMrn := assetMrnName.Mrn
		asset := r.data.Assets[assetMrn]
		target := asset.Name
		if target == "" {
			target = assetMrn
		}

		r.out(r.Printer.H2("Asset: (" + reportdoc.PlatformName(asset) + ") " + target))
		r.assetBodyPrinted = false

		errorMsg, ok := r.data.Errors[assetMrn]
		if ok && policy.IsNotApplicableMessage(errorMsg) {
			// Not a failure: the scan has other assets, or it says so itself.
			r.out("No policy applies to this asset, so it was not scanned.")
			r.out(NewLineCharacter + NewLineCharacter)
			continue
		}
		if ok {
			// A classified failure leads with its kind, the way mql prints one.
			if d := r.data.ErrorDetails[assetMrn]; d != nil {
				errorMsg = describeErrorDetail(d) + ": " + errorMsg
			}
			r.out(r.Printer.Error(errorMsg))
			r.out(NewLineCharacter + NewLineCharacter)
			continue
		}

		report, ok := r.data.Reports[assetMrn]
		if !ok {
			// nothing to do, we get an error message in the summary code
			continue
		}
		if report == nil {
			// the asset didn't match any policy, so no report was generated
			continue
		}

		resolved, ok := r.data.ResolvedPolicies[assetMrn]
		if !ok {
			// nothing to do, we get an additional error message in the summary code
			continue
		}

		if r.Conf.printControls {
			r.printAssetControls(resolved, report, controls, assetMrn, asset)
		}

		if r.Conf.printData || r.Conf.printChecks {
			r.printAssetQueries(resolved, report, queries, previewChecks, assetMrn, asset)
		}

		if r.Conf.printChecks {
			r.printExceptionDecisions(assetMrn)
		}

		if r.Conf.printRisks {
			r.printAssetRisks(resolved, report, assetMrn, asset)
		}

		if r.Conf.printVulnerabilities {
			r.printVulns(assetMrn)
		}

	}
	r.out(NewLineCharacter)
}

// TODO: this should be done during the execution, as queries come in, not at the end!
// Remove all this code and migrate it to tap or something
// ============================= vv ============================================

func (r *defaultReporter) printAssetControls(resolved *policy.ResolvedPolicy, report *policy.Report, controls map[string]*policy.Control, assetMrn string, asset *inventory.Asset) {
	var scores []*policy.Score
	for _, rj := range resolved.CollectorJob.ReportingJobs {
		if rj.Type != policy.ReportingJob_CONTROL {
			continue
		}

		score, ok := report.Scores[rj.QrId]
		if !ok {
			log.Warn().Str("control", rj.QrId).Msg("missing score for control")
		}

		scores = append(scores, score)
	}

	if len(scores) == 0 {
		return
	}

	sort.Slice(scores, func(i, j int) bool {
		return scores[i].QrId < scores[j].QrId
	})

	r.beginAssetSection()
	r.out("Compliance controls:" + NewLineCharacter)

	for i := range scores {
		score := scores[i]
		control, ok := controls[score.QrId]
		if !ok {
			r.out("Couldn't find any controls for " + score.QrId)
			r.out(NewLineCharacter)
			continue
		}

		r.printControl(score, control, resolved, report)
	}
}

func (r *defaultReporter) printControl(score *policy.Score, control *policy.Control, resolved *policy.ResolvedPolicy, report *policy.Report) {
	title := control.Title
	if title == "" {
		title = control.Mrn
	}

	switch score.Type {
	case policy.ScoreType_Error:
		r.out(termenv.String("! Error:      ").Foreground(r.Colors.Error).String())
		r.out(title)
		r.out(NewLineCharacter)
		if !r.Conf.isCompact {
			errorMessage := strings.ReplaceAll(score.Message, "\n", NewLineCharacter)
			r.out(termenv.String("  Message:    " + errorMessage).Foreground(r.Colors.Error).String())
			r.out(NewLineCharacter)
		}
	case policy.ScoreType_Unknown, policy.ScoreType_Unscored:
		r.out(termenv.String(". Unknown:    ").Foreground(r.Colors.Disabled).String())
		r.out(title)
		r.out(NewLineCharacter)

	case policy.ScoreType_Skip:
		r.out(termenv.String(". Skipped:    ").Foreground(r.Colors.Disabled).String())
		r.out(title)
		r.out(NewLineCharacter)

	case policy.ScoreType_Result:
		var passfail string
		if score.Value == 100 {
			passfail = termenv.String("✓ Pass:  ").Foreground(r.Colors.Success).String()
		} else {
			passfail = termenv.String("✕ Fail:  ").Foreground(r.Colors.High).String()
		}

		r.out(passfail + title + NewLineCharacter)

	default:
		r.out("unknown result for " + title + NewLineCharacter)
	}
}

// FIXME v12: This is a temporary workaround to deal with the fact that scores don't carry information about success or failure
type simpleScore struct {
	Value uint32
	// Scanned is the value from the scan, which decides the exit code. Value can
	// be adjusted for display.
	Scanned uint32
	Type    uint32
	Message string
	Success bool
	Rating  policy.ScoreRating
	// What the check's data is missing, or why it could not be assessed
	// (mql ADR-46).
	ErrorDetails []*llx.ErrorDetail
}

type previewGroup struct {
	until          int64
	sortedFailures []string
}

func (r *defaultReporter) printAssetQueries(resolved *policy.ResolvedPolicy, report *policy.Report, queries map[string]*policy.Mquery, checkToPreview map[string]*policy.PolicyGroup, assetMrn string, asset *inventory.Asset) {
	results := report.RawResults()

	if r.Conf.printData {
		dataQueriesOutput := ""
		resolved.WithDataQueries(func(id string, query *policy.ExecutionQuery) {
			data := query.Code.FilterResults(results)
			result := r.Printer.Datas(query.Code, data)
			if result == "" {
				return
			}
			if r.Conf.isCompact {
				result = stringx.MaxLines(10, result)
			}
			dataQueriesOutput += result + NewLineCharacter
		})

		if len(dataQueriesOutput) > 0 {
			r.beginAssetSection()
			r.out("Data queries:" + NewLineCharacter)
			r.out(dataQueriesOutput)
		}
	}

	previewGroups := map[int]*previewGroup{
		math.MaxInt: {until: math.MaxInt},
	}
	for _, pg := range checkToPreview {
		until := math.MaxInt
		if pg.Valid != nil && pg.Valid.Until != nil {
			until = int(pg.Valid.Until.Seconds)
		}
		previewGroups[until] = &previewGroup{}
	}

	if r.Conf.printChecks {
		exceptionSet := reportdoc.AssetExceptions(r.data, assetMrn)

		// Build a map of matched queries keyed by MRN. We use the resolved
		// policy's CHECK reporting jobs to determine which queries actually
		// apply to this asset, rather than the bundle's QueryMap which may
		// return queries that don't match the asset's platform.
		matchedByMrn := map[string]*policy.Mquery{}
		if r.bundle != nil {
			for _, job := range resolved.CollectorJob.ReportingJobs {
				if job.Type != policy.ReportingJob_CHECK && job.Type != policy.ReportingJob_CHECK_AND_DATA_QUERY {
					continue
				}
				query, ok := r.bundle.Queries[job.QrId]
				if !ok || query == nil || query.CodeId == "" {
					continue
				}
				if _, ok := resolved.CollectorJob.ReportingQueries[query.CodeId]; !ok {
					continue
				}
				matchedByMrn[query.Mrn] = query
			}
		}

		foundChecks := map[string]simpleScore{}
		sortedPassed := []string{}
		sortedWarnings := []string{}
		sortedFailed := []string{}
		sortedExceptions := []string{}
		sortedPreview := []string{}
		sortedErrors := []string{}
		sortedSkipped := []string{}

		for mrn, query := range matchedByMrn {
			pscore, ok := report.Scores[mrn]
			if !ok {
				r.out("Couldn't find any queries for score of " + mrn)
				continue
			}

			// FIXME v12: this is only a workaround for a deeper bug with the score value
			// It stays local: the exit code is decided on the same score.
			isSuccess := pscore.Value == 100
			value := pscore.Value
			if query.Impact != nil && query.Impact.Value != nil {
				floor := 100 - uint32(query.Impact.Value.Value)
				value = max(value, floor)
			}

			rated := pscore.CloneVT()
			rated.Value = value
			rating := rated.Rating()
			score := simpleScore{
				Value:        value,
				Scanned:      pscore.Value,
				Type:         pscore.Type,
				Message:      pscore.Message,
				Rating:       rating,
				ErrorDetails: pscore.ErrorDetails,
				// FIXME v12: this is incorrect because the score value is 100 for failing checks whose impact is 0
				Success: isSuccess,
			}
			foundChecks[mrn] = score

			// A check in preview gets a section of its own; the other
			// excepted checks share Exceptions.
			exception, isException := exceptionSet[mrn]
			if !isException {
				exception, isException = exceptionSet[query.CodeId]
			}
			if isException {
				if exception == reportdoc.ExceptionPreview {
					sortedPreview = append(sortedPreview, mrn)
				} else {
					sortedExceptions = append(sortedExceptions, mrn)
				}
				continue
			}

			// Only a rated result has a risk the threshold can judge, the same
			// rule policy.WorstCheckScore applies to the exit code. An error,
			// a skip or an unfinished check carries a value of 0, which would
			// otherwise list it as a failure at risk 100.
			if pscore.Type == policy.ScoreType_Error {
				sortedErrors = append(sortedErrors, mrn)
			} else if pscore.Type != policy.ScoreType_Result || score.Rating == policy.ScoreRating_unrated {
				sortedSkipped = append(sortedSkipped, mrn)
			} else if score.Success {
				sortedPassed = append(sortedPassed, mrn)
			} else if r.RiskThreshold != DEFAULT_RISK_THRESHOLD && (100-score.Scanned) < uint32(r.RiskThreshold) {
				sortedWarnings = append(sortedWarnings, mrn)
			} else {
				if g, ok := checkToPreview[query.Mrn]; ok {
					var pg *previewGroup
					if g != nil && g.Valid != nil && g.Valid.Until != nil {
						pg = previewGroups[int(g.Valid.Until.Seconds)]
					} else {
						pg = previewGroups[math.MaxInt]
					}
					pg.sortedFailures = append(pg.sortedFailures, mrn)
				} else {
					sortedFailed = append(sortedFailed, mrn)
				}
			}
		}

		sort.Slice(sortedPassed, func(i, j int) bool {
			return matchedByMrn[sortedPassed[i]].Title < matchedByMrn[sortedPassed[j]].Title
		})

		sort.Slice(sortedWarnings, func(i, j int) bool {
			ida := sortedWarnings[i]
			idb := sortedWarnings[j]
			a := foundChecks[ida].Value
			b := foundChecks[idb].Value
			if a == b {
				return matchedByMrn[ida].Title < matchedByMrn[idb].Title
			}
			return a > b
		})

		sort.Slice(sortedFailed, func(i, j int) bool {
			ida := sortedFailed[i]
			idb := sortedFailed[j]
			a := foundChecks[ida].Value
			b := foundChecks[idb].Value
			if a == b {
				return matchedByMrn[ida].Title < matchedByMrn[idb].Title
			}
			return a > b
		})

		if len(sortedPassed) != 0 {
			r.beginAssetSection()
			r.out("Passing:" + NewLineCharacter)
			for _, mrn := range sortedPassed {
				r.printCheck(foundChecks[mrn], matchedByMrn[mrn], resolved, report, results, false)
			}
		}

		byTitle := func(mrns []string) {
			sort.Slice(mrns, func(i, j int) bool {
				return matchedByMrn[mrns[i]].Title < matchedByMrn[mrns[j]].Title
			})
		}

		if len(sortedSkipped) != 0 {
			byTitle(sortedSkipped)
			r.beginAssetSection()
			r.out("Skipped:" + NewLineCharacter)
			for _, mrn := range sortedSkipped {
				r.printCheck(foundChecks[mrn], matchedByMrn[mrn], resolved, report, results, false)
			}
		}

		if len(sortedWarnings) != 0 {
			r.beginAssetSection()
			r.out("Warnings (below risk threshold " + strconv.Itoa(r.RiskThreshold) + "):" + NewLineCharacter)
			for _, mrn := range sortedWarnings {
				r.printCheck(foundChecks[mrn], matchedByMrn[mrn], resolved, report, results, false)
			}
		}

		times := []int{}
		for t, pg := range previewGroups {
			if len(pg.sortedFailures) != 0 {
				times = append(times, t)
			}
		}
		sort.Ints(times)
		for _, unixTime := range slices.Backward(times) {
			r.beginAssetSection()

			deadline := time.Unix(int64(unixTime), 0)
			diff := timediff.TimeDiff(deadline)
			r.out("Remediation deadline: " + deadline.Format("2006/01/02") + " (" + diff + ")\n")

			group := previewGroups[unixTime]
			sort.Slice(group.sortedFailures, func(i, j int) bool {
				ida := group.sortedFailures[i]
				idb := group.sortedFailures[j]
				a := foundChecks[ida].Value
				b := foundChecks[idb].Value
				if a == b {
					return matchedByMrn[ida].Title < matchedByMrn[idb].Title
				}
				return a > b
			})

			for _, mrn := range group.sortedFailures {
				// we have to force the score type for the printer here,
				// so we can see it as a failure and not as a skip
				score := foundChecks[mrn]
				score.Type = policy.ScoreType_Result
				ps := policy.Score{Value: score.Value, Type: score.Type, ScoreCompletion: 100}
				score.Rating = ps.Rating()
				r.printCheck(score, matchedByMrn[mrn], resolved, report, results, false)
			}
		}

		if len(sortedPreview) > 0 {
			r.beginAssetSection()
			byTitle(sortedPreview)
			r.out("Preview:" + NewLineCharacter)
			for _, mrn := range sortedPreview {
				r.printCheck(foundChecks[mrn], matchedByMrn[mrn], resolved, report, results, true)
			}
		}

		if len(sortedExceptions) > 0 {
			r.beginAssetSection()

			sort.Slice(sortedExceptions, func(i, j int) bool {
				return matchedByMrn[sortedExceptions[i]].Title < matchedByMrn[sortedExceptions[j]].Title
			})

			r.out("Exceptions:" + NewLineCharacter)
			for _, mrn := range sortedExceptions {
				r.printCheck(foundChecks[mrn], matchedByMrn[mrn], resolved, report, results, true)
			}
		}

		if len(sortedErrors) != 0 {
			byTitle(sortedErrors)
			r.beginAssetSection()
			if r.RiskThreshold != DEFAULT_RISK_THRESHOLD {
				r.out("Errors (not judged by the risk threshold):" + NewLineCharacter)
			} else {
				r.out("Errors:" + NewLineCharacter)
			}
			for _, mrn := range sortedErrors {
				r.printCheck(foundChecks[mrn], matchedByMrn[mrn], resolved, report, results, false)
			}
		}

		if len(sortedFailed) != 0 {
			r.beginAssetSection()
			if r.RiskThreshold != DEFAULT_RISK_THRESHOLD {
				r.out("Failures (at or above risk threshold " + strconv.Itoa(r.RiskThreshold) + "):" + NewLineCharacter)
			} else {
				r.out("Failing:" + NewLineCharacter)
			}
			for _, mrn := range sortedFailed {
				r.printCheck(foundChecks[mrn], matchedByMrn[mrn], resolved, report, results, false)
			}
		}
	}
}

func (r *defaultReporter) printAssetRisks(resolved *policy.ResolvedPolicy, report *policy.Report, assetMrn string, asset *inventory.Asset) {
	if report.Risks == nil || len(report.Risks.Items) == 0 {
		return
	}

	if len(r.bundle.RiskFactors) == 0 {
		log.Warn().Msg("found risk factors in report, but none are in the bundle for printing")
		return
	}

	allowedRiskMrns := map[string]bool{}
	for _, s := range report.Scores {
		for _, r := range s.RiskFactors.GetItems() {
			allowedRiskMrns[r.Mrn] = true
		}
	}

	// TODO: we need to get the risk factors that apply for vulnerabilities
	// This is currently not supported

	var res strings.Builder
	for i := range report.Risks.Items {
		risk := report.Risks.Items[i]
		if !risk.IsDetected {
			continue
		}
		if !allowedRiskMrns[risk.Mrn] {
			continue
		}

		var text string

		riskInfo, ok := r.bundle.RiskFactors[risk.Mrn]
		if !ok {
			text = risk.Mrn
		} else {
			text = riskInfo.Title
		}

		if risk.Risk > 0 {
			text = termenv.String("✕ " + text).Foreground(r.Colors.High).String()
		} else {
			text = termenv.String("✓ " + text).Foreground(r.Colors.Success).String()
		}

		res.WriteString(text + NewLineCharacter)
	}
	out := res.String()

	r.beginAssetSection()
	r.out("Risks / Preventive Controls:" + NewLineCharacter)
	if out != "" {
		r.out(out)
	} else {
		r.out(termenv.String("✓ no downgrading risks detected" + NewLineCharacter).Foreground(r.Colors.Disabled).String())
	}
}

func checkStatus(symbol string, status string) string {
	return fmt.Sprintf("%s %-16s", symbol, status+":")
}

// only works with type == policy.ScoreType_Result
func (r *defaultReporter) printScore(title string, score simpleScore, query *policy.Mquery, faint bool) string {
	color := cnspecComponents.DefaultRatingColors.Color(score.Rating)

	var passfail string
	if score.Success {
		passfail = r.styled("✓ ", faint).Foreground(r.Colors.Success).String()
	} else {
		scoreIndicator := ""
		if query.Impact != nil {
			scoreIndicator = " (" + strconv.Itoa(100-int(score.Value)) + ")"
		}
		scoreSymbol := "✕"
		if r.RiskThreshold != DEFAULT_RISK_THRESHOLD && (100-score.Scanned) < uint32(r.RiskThreshold) {
			scoreSymbol = "!"
		}
		passfail = r.styled(checkStatus(scoreSymbol, score.Rating.Text()+scoreIndicator), faint).Foreground(color).String()
	}

	title = r.styled(title, faint).String()
	return passfail + title + NewLineCharacter
}

func (r *defaultReporter) printCheck(score simpleScore, query *policy.Mquery, resolved *policy.ResolvedPolicy, report *policy.Report, results map[string]*llx.RawResult, faint bool) {
	title := query.Title
	if title == "" {
		title = query.Mrn
	}

	switch score.Type {
	case policy.ScoreType_Error:
		r.out(r.styled(checkStatus("!", "Error"), faint).Foreground(r.Colors.Error).String())
		r.out(r.styled(title, faint).String())
		r.out(NewLineCharacter)
		if !r.Conf.isCompact {
			errorMessage := strings.ReplaceAll(score.Message, "\n", NewLineCharacter)
			r.out(r.styled("  Message:    "+errorMessage, faint).Foreground(r.Colors.Error).String())
			r.out(NewLineCharacter)
		}
	case policy.ScoreType_Unknown, policy.ScoreType_Unscored:
		r.out(r.styled(checkStatus(".", "Unknown"), faint).Foreground(r.Colors.Disabled).String())
		r.out(r.styled(title, faint).String())
		r.out(NewLineCharacter)

	case policy.ScoreType_Skip:
		r.out(r.styled(checkStatus(".", "Skipped"), faint).Foreground(r.Colors.Disabled).String())
		r.out(r.styled(title, faint).String())
		r.out(NewLineCharacter)

	case policy.ScoreType_Result:
		r.out(r.printScore(title, score, query, faint))
		// A result assessed on incomplete data says so right below it, or it
		// reads as complete (mql ADR-46 §8).
		for _, line := range coverageGapLines(score.ErrorDetails) {
			r.out(r.styled("  "+line, faint).Foreground(r.Colors.Disabled).String())
			r.out(NewLineCharacter)
		}

		// additional information about the failed query
		if !r.Conf.isCompact && score.Value != 100 {
			queryString := strings.ReplaceAll(stringx.Indent(4, query.Query), "\n", NewLineCharacter)
			r.out("  Query:" + NewLineCharacter + queryString)
			r.out(NewLineCharacter)

			codeBundle := resolved.GetCodeBundle(query)
			if codeBundle == nil {
				r.out(r.Printer.Error("failed to find code bundle for query '" + query.Mrn + "' in bundle"))
			} else {
				r.out("  Result:" + NewLineCharacter)
				assessment := policy.Query2Assessment(codeBundle, report)
				if assessment != nil {
					assessmentString := stringx.Indent(4, r.Printer.Assessment(codeBundle, assessment))
					assessmentString = strings.ReplaceAll(assessmentString, "\n", NewLineCharacter)
					r.out(assessmentString)
				} else {
					data := codeBundle.FilterResults(results)
					result := stringx.Indent(4, r.Printer.Results(codeBundle, data))
					result = strings.ReplaceAll(result, "\n", NewLineCharacter)
					r.out(result)
				}
			}
			r.out(NewLineCharacter)
		}
	default:
		r.out("unknown result for " + title + NewLineCharacter)
	}
}

// ============================= ^^ ============================================

func (r *defaultReporter) printVulns(assetMrn string) {
	print := r.Printer

	assessment := r.data.VulnAssessments[assetMrn]
	vulnReport := r.data.VulnReports[assetMrn]
	if assessment == nil && vulnReport == nil {
		return
	}
	r.beginAssetSection()
	r.out(print.Primary("Vulnerabilities:" + NewLineCharacter))

	if vulnReport == nil || vulnReport.GetStats() == nil {
		r.printVulnsNotAssessed(assessment, r.data.Assets[assetMrn].GetUrl())
		return
	}

	r.printVulnList(vulnReport)
	r.printVulnSummary(vulnReport)
}

// printVulnsNotAssessed says why there are no vulnerability results. It never
// prints a score: no data is not zero findings.
func (r *defaultReporter) printVulnsNotAssessed(assessment *policy.VulnAssessment, assetUrl string) {
	line := ". Not assessed: " + vulnNotAssessedReason(assessment)
	r.out(termenv.String(line).Foreground(r.Colors.Disabled).String())
	r.out(NewLineCharacter)
	// An unsupported platform has no results in the platform either.
	if assetUrl != "" && assessment.GetState() != policy.VulnResultState_VULN_RESULT_STATE_UNSUPPORTED {
		r.out("  See the results in Mondoo Platform: " + assetUrl)
		r.out(NewLineCharacter)
	}
	r.out(NewLineCharacter)
}

func (r *defaultReporter) printVulnList(report *mvd.VulnReport) {
	if report.Stats.Advisories.GetTotal() == 0 {
		color := cnspecComponents.DefaultRatingColors.Color(policy.ScoreRating_aPlus)
		indicatorChar := '■'
		title := "No advisories found"
		state := "(passed)"
		r.out(termenv.String(string(indicatorChar), title, state).Foreground(color).String())
		r.out(NewLineCharacter + NewLineCharacter)
		return
	}
	r.out(RenderVulnReport(report))
}

func (r *defaultReporter) printVulnSummary(report *mvd.VulnReport) {
	if report.GetStats() == nil {
		return
	}
	cvss := cnspecComponents.IntScore2Float(report.Stats.Score)

	// TODO: the CVSS score is not equal to the advisory policy score above.
	// So we need to grab it and translate it, to get to the right color
	vulnScore := &policy.Score{
		Value:           uint32(100 - report.Stats.Score),
		Type:            policy.ScoreType_Result,
		ScoreCompletion: 100,
		DataCompletion:  100,
	}

	r.out(r.scoreColored(vulnScore.Rating(), fmt.Sprintf("Overall CVSS score: %.1f%s%s", cvss, NewLineCharacter, NewLineCharacter)))
}
