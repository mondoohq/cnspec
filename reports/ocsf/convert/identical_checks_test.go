// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package convert

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

// Two checks with the same MQL share a code id and one result; each is a
// finding of its own.
func TestIdenticalChecksAreAllFindings(t *testing.T) {
	yr, err := reportfixture.IdenticalChecksScan()
	require.NoError(t, err)

	events := toOcsf(t, yr)
	titles := map[string]string{}
	for _, finding := range events.ComplianceFindings {
		titles[finding.FindingInfo.UID] = finding.FindingInfo.Title
	}
	assert.Equal(t, map[string]string{
		"check-a/" + reportfixture.IdenticalChecksAsset: "Check A",
		"check-b/" + reportfixture.IdenticalChecksAsset: "Check B",
	}, titles)
}
