// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

// Two checks with the same MQL share a code id and one result; each is a
// check of its own, at its own impact.
func TestIdenticalChecksAreAllListed(t *testing.T) {
	yr, err := reportfixture.IdenticalChecksScan()
	require.NoError(t, err)

	assets := Assets(yr)
	require.Len(t, assets, 1)
	impacts := map[string]int32{}
	for _, check := range assets[0].Checks {
		impacts[check.MRN()] = check.Impact
	}
	assert.Equal(t, map[string]int32{
		reportfixture.IdenticalCheckA: 80,
		reportfixture.IdenticalCheckB: 20,
	}, impacts)
}
