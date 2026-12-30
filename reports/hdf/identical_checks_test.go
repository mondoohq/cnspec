// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package hdf

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

// Two checks with the same MQL share a code id and one result; each is a
// control of its own, at its own impact.
func TestIdenticalChecksAreAllControls(t *testing.T) {
	pinHDFClock(t)
	yr, err := reportfixture.IdenticalChecksScan()
	require.NoError(t, err)

	report := toHDF(t, yr)
	require.Len(t, report.Profiles, 1)
	impacts := map[string]float64{}
	for _, control := range report.Profiles[0].Controls {
		impacts[control.ID] = control.Impact
	}
	assert.Equal(t, map[string]float64{"check-a": 0.8, "check-b": 0.2}, impacts)
}
