// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// The walk over an asset's checks, and the choice of which class each one goes
// out as. Both classes report every check; what the event looks like is the
// business of compliance.go and detection.go, and neither of them holds the
// other's branch.

package convert

import (
	"maps"
	"slices"

	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/reports/ocsf"
	"go.mondoo.com/cnspec/reports/reportdoc"
)

// addCheckFindings emits one finding per reporting check of an asset. One code
// id can stand for several checks, and each of them is a finding.
func (c *converter) addCheckFindings(events *ocsf.Events, r *policy.ReportCollection, ctx *assetContext, queries map[string][]*policy.Mquery) {
	report, ok := r.Reports[ctx.assetMrn]
	if !ok {
		return
	}
	resolved, ok := r.ResolvedPolicies[ctx.assetMrn]
	if !ok || resolved.CollectorJob == nil {
		return
	}

	checks := reportdoc.AssetChecks(queries, resolved)
	excepted := reportdoc.AssetExceptions(r, ctx.assetMrn)
	for _, id := range slices.Sorted(maps.Keys(report.Scores)) {
		score := report.Scores[id]
		for _, query := range checks[id] {
			exception, isExcepted := excepted[query.Mrn]
			// Both classes report every check, passing ones included, with the outcome
			// in status_code. A detection stream that dropped the passes would not be
			// a complete record of the scan on its own.
			if c.detection() {
				finding := c.detectionFinding(resolved, report, query, score, ctx)
				if isExcepted {
					finding.StatusID, finding.Status = exceptedStatus()
					finding.Unmapped = withException(finding.Unmapped, exception)
				}
				events.DetectionFindings = append(events.DetectionFindings, finding)
			} else {
				finding := c.complianceFinding(resolved, report, query, score, ctx)
				if isExcepted {
					finding.StatusID, finding.Status = exceptedStatus()
					finding.Unmapped = withException(finding.Unmapped, exception)
				}
				events.ComplianceFindings = append(events.ComplianceFindings, finding)
			}
		}
	}
}

// exceptedStatus is the finding status of a check that cnspec excepts from
// scoring and from --risk-threshold, such as a check in preview (see
// policy.ResolvedPolicy.ExceptedQrIds). It is suppressed: reported, and not
// to be acted on. status_code and the compliance verdict keep the outcome, so
// the finding still says whether the check failed.
func exceptedStatus() (int, string) {
	return ocsf.StatusSuppressed, ocsf.StatusName(ocsf.StatusSuppressed)
}

// withException adds why a suppressed finding's check is excepted, such as
// "preview", to its unmapped attributes. OCSF has no attribute for it:
// status_detail is taken by the check's assessment on a detection finding.
func withException(unmapped map[string]string, exception reportdoc.Exception) map[string]string {
	if exception == reportdoc.ExceptionUnknown {
		return unmapped
	}
	if unmapped == nil {
		unmapped = map[string]string{}
	}
	unmapped["exception"] = string(exception)
	return unmapped
}

// assetErrorUID identifies the finding that stands in for a whole failed scan.
const assetErrorUID = "asset-error"

// addAssetError reports an asset that could not be scanned at all. Without it the
// asset would silently look clean: it has no checks and therefore no findings.
func (c *converter) addAssetError(events *ocsf.Events, r *policy.ReportCollection, ctx *assetContext) {
	errMsg, ok := r.Errors[ctx.assetMrn]
	if !ok || errMsg == "" {
		return
	}

	if c.detection() {
		events.DetectionFindings = append(events.DetectionFindings, c.detectionAssetError(errMsg, ctx))
		return
	}
	events.ComplianceFindings = append(events.ComplianceFindings, c.complianceAssetError(errMsg, ctx))
}

// assetErrorInfo is the finding_info both classes give a failed scan. Its uid is
// per-asset for the same reason a check's is: a fleet scan where a hundred assets
// were unreachable is a hundred findings, not one repeated.
func (c *converter) assetErrorInfo(ctx *assetContext) ocsf.FindingInfo {
	return ocsf.FindingInfo{
		UID:         findingUID(assetErrorUID, ctx),
		Title:       "Asset scan error",
		Desc:        "cnspec could not complete the scan of this asset. No policy results are available for it.",
		CreatedTime: c.now,
		Types:       []string{"Scan Error"},
		DataSources: []string{productName},
	}
}

// assetErrorUnmapped is what a failed scan carries that OCSF has no attribute
// for. There is no check behind it, so the asset is all there is to say.
func assetErrorUnmapped(ctx *assetContext) map[string]string {
	res := map[string]string{}
	if ctx.assetMrn != "" {
		res["asset_mrn"] = ctx.assetMrn
	}
	return res
}

// assetErrorSeverity is High because a scan that did not run leaves every check
// unanswered, which is worse than a single check erroring out.
const assetErrorSeverity = ocsf.SeverityHigh
