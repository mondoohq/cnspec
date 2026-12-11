// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package convert

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
	"go.mondoo.com/cnspec/reports/ocsf"
)

// A failing check that cnspec excepts from scoring, here by a preview on the
// check or on its whole policy, is a suppressed finding. Its compliance
// verdict and status_code stay the outcome, so the finding still says the
// check failed.
func TestExceptedChecksAreSuppressedFindings(t *testing.T) {
	for name, findings := range map[string]ocsf.FindingClasses{
		"compliance": ocsf.FindingsCompliance,
		"detection":  ocsf.FindingsDetection,
	} {
		t.Run(name, func(t *testing.T) {
			yr, err := reportfixture.ExceptedChecksScan()
			require.NoError(t, err)
			events, err := convertAt(yr, Options{Version: ocsf.DefaultVersion, Findings: findings}, fixedScanTime)
			require.NoError(t, err)

			type status struct {
				ID   int
				Name string
				Code string
			}
			statuses := map[string]status{}
			for _, f := range events.ComplianceFindings {
				assert.Equal(t, ocsf.ComplianceStatusFail, f.Compliance.StatusID, f.FindingInfo.Title)
				statuses[f.FindingInfo.Title] = status{f.StatusID, f.Status, f.StatusCode}
			}
			for _, f := range events.DetectionFindings {
				statuses[f.FindingInfo.Title] = status{f.StatusID, f.Status, f.StatusCode}
			}

			suppressed := status{ocsf.StatusSuppressed, "Suppressed", "FAIL"}
			assert.Equal(t, map[string]status{
				"Check Scored":         {ocsf.StatusNew, "New", "FAIL"},
				"Check Preview":        suppressed,
				"Check Preview Policy": suppressed,
			}, statuses)
		})
	}
}
