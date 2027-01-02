// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy/scan"
	"go.mondoo.com/mql"
	mqlconfig "go.mondoo.com/mql/cli/config"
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

func TestFeatureOptOutCommaSeparatedConfig(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.SetConfigType("yaml")
	require.NoError(t, viper.ReadConfig(strings.NewReader("features: noUploadResultsV2,noUploadResourcesData\n")))

	opts, err := mqlconfig.Read()
	require.NoError(t, err)

	enabled, disabled := scan.ParseFeatureFlags(opts.Features)
	assert.False(t, enabled.IsActive(mql.UploadResultsV2))
	assert.False(t, enabled.IsActive(mql.UploadResourcesData))
	assert.True(t, disabled.IsActive(mql.UploadResultsV2))
	assert.True(t, disabled.IsActive(mql.UploadResourcesData))
}
