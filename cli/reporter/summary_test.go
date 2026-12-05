// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/cli/printer"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
)

// A scan in which every asset fails to connect resolves no policies, so its
// report collection has no bundle. The summary must still list the assets as
// errored instead of panicking.
func TestSummaryWithoutBundle(t *testing.T) {
	const mrn = "//assets.api.mondoo.app/spaces/test/assets/1"
	report := &policy.ReportCollection{
		Assets: map[string]*inventory.Asset{mrn: {Name: "unreachable"}},
		Errors: map[string]string{mrn: "failed to connect"},
	}
	require.Nil(t, report.Bundle)

	s := NewSummaryRenderer(&printer.DefaultPrinter)
	stats := s.GenerateStats(report)
	require.Contains(t, stats.assetScores, mrn)
	assert.Equal(t, policy.ScoreType_Error, stats.assetScores[mrn].Type)
	assert.Equal(t, "failed to connect", stats.assetScores[mrn].Message)
	assert.Empty(t, stats.policyStats)

	assert.Contains(t, s.Render(report), "unreachable")
}
