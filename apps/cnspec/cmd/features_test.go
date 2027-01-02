// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy/scan"
	"go.mondoo.com/mql"
)

func TestScanAdvertisesRateLimitRetry(t *testing.T) {
	f := withRateLimitRetry(mql.DefaultFeatures)
	assert.True(t, f.IsActive(mql.RateLimitRetry))
	assert.Equal(t, len(f), len(withRateLimitRetry(f)))
}

func TestFeatureOptOut(t *testing.T) {
	enabled, disabled := scan.ParseFeatureFlags([]string{"noUploadResultsV2"})
	assert.False(t, enabled.IsActive(mql.UploadResultsV2))
	assert.True(t, disabled.IsActive(mql.UploadResultsV2))
	assert.True(t, enabled.IsActive(mql.StoreResourcesData))
}
