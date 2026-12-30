// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"sync"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
)

// NoOpReporter keeps no asset reports and no errors, so a scan with
// ReportType_NONE prints nothing. It still tracks whether every asset
// scanned and the worst score it saw, because the CLI exit status is derived
// from ScanResult.Ok and ScanResult.WorstScore for every report type.
type NoOpReporter struct {
	mu              sync.Mutex
	outcome         scanOutcome
	worstScore      *policy.Score
	worstCheckScore *policy.Score
}

func NewNoOpReporter() Reporter {
	return &NoOpReporter{}
}

func (r *NoOpReporter) AddBundle(bundle *policy.Bundle) {}

func (r *NoOpReporter) AddReport(asset *inventory.Asset, results *AssetReport) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.outcome.addReport()
	r.worstScore = lowerScore(r.worstScore, results.Report.GetScore())
	r.worstCheckScore = lowerScore(r.worstCheckScore, policy.WorstCheckScore(results.ResolvedPolicy, results.Report))
}

// AddScanError logs the error, because ReportType_NONE prints no report and
// this log line is the only place the reason a scan failed ever shows up.
func (r *NoOpReporter) AddScanError(asset *inventory.Asset, err error) {
	ev, msg := log.Error(), "could not complete scan for asset"
	if policy.IsNotApplicable(err) {
		ev, msg = log.Info(), "no policy applies to the asset"
	}
	ev = ev.Err(err).Str("asset", findNameForAsset(asset))
	if asset != nil && asset.Mrn != "" {
		ev = ev.Str("asset-mrn", asset.Mrn)
	}
	ev.Msg(msg)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.outcome.addError(err)
}

func (r *NoOpReporter) Reports() *ScanResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	return &ScanResult{
		Ok:              r.outcome.ok(),
		WorstScore:      r.worstScore,
		WorstCheckScore: r.worstCheckScore,
		Result:          &ScanResult_None{None: &Empty{}},
	}
}
