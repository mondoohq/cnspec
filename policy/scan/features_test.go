// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql"
)

func TestParseFeatureFlags(t *testing.T) {
	t.Run("no flags keeps the default features unchanged", func(t *testing.T) {
		enabled, disabled := ParseFeatureFlags(nil)
		assert.Equal(t, mql.DefaultFeatures, enabled)
		assert.Empty(t, disabled)
	})

	t.Run("no prefix removes a default feature and records the opt-out", func(t *testing.T) {
		enabled, disabled := ParseFeatureFlags([]string{"noStoreResourcesData"})
		assert.False(t, enabled.IsActive(mql.StoreResourcesData))
		assert.True(t, disabled.IsActive(mql.StoreResourcesData))
	})

	t.Run("no prefix records an opt-out for an opt-in feature", func(t *testing.T) {
		enabled, disabled := ParseFeatureFlags([]string{"noUploadResultsV2"})
		assert.False(t, enabled.IsActive(mql.UploadResultsV2))
		assert.True(t, disabled.IsActive(mql.UploadResultsV2))
	})

	t.Run("last flag wins", func(t *testing.T) {
		enabled, disabled := ParseFeatureFlags([]string{"UploadResultsV2", "noUploadResultsV2"})
		assert.False(t, enabled.IsActive(mql.UploadResultsV2))
		assert.True(t, disabled.IsActive(mql.UploadResultsV2))

		enabled, disabled = ParseFeatureFlags([]string{"noUploadResultsV2", "UploadResultsV2"})
		assert.True(t, enabled.IsActive(mql.UploadResultsV2))
		assert.False(t, disabled.IsActive(mql.UploadResultsV2))
	})
}

func TestWithServerFeaturesRespectsLocalOptOut(t *testing.T) {
	t.Run("skips a server-activated feature that was disabled locally", func(t *testing.T) {
		enabled, disabled := ParseFeatureFlags([]string{"noUploadResultsV2"})
		ctx := mql.SetFeatures(context.Background(), enabled)
		ctx = WithDisabledFeatureSet(ctx, disabled)

		ctx = withServerFeatures(ctx, []string{"UploadResultsV2", "TerraformResolveVars"})
		assert.False(t, mql.GetFeatures(ctx).IsActive(mql.UploadResultsV2))
		assert.True(t, mql.GetFeatures(ctx).IsActive(mql.TerraformResolveVars))
	})

	t.Run("local opt-out removes an already active feature too", func(t *testing.T) {
		ctx := mql.SetFeatures(context.Background(), append(mql.Features{byte(mql.UploadResultsV2)}, mql.DefaultFeatures...))
		ctx = WithDisabledFeatures(ctx, mql.UploadResultsV2)
		assert.False(t, mql.GetFeatures(ctx).IsActive(mql.UploadResultsV2))
		assert.True(t, IsFeatureDisabled(ctx, mql.UploadResultsV2))

		ctx = withServerFeatures(ctx, []string{"UploadResultsV2"})
		assert.False(t, mql.GetFeatures(ctx).IsActive(mql.UploadResultsV2))
	})

	t.Run("server can still activate features without a local opt-out", func(t *testing.T) {
		ctx := mql.SetFeatures(context.Background(), mql.DefaultFeatures)
		ctx = withServerFeatures(ctx, []string{"UploadResultsV2"})
		assert.True(t, mql.GetFeatures(ctx).IsActive(mql.UploadResultsV2))
	})
}

func TestValidateFeatureSet(t *testing.T) {
	t.Run("local opt-out of a dependency required by a server feature fails early", func(t *testing.T) {
		enabled, disabled := ParseFeatureFlags([]string{"noUploadResultsV2"})
		ctx := mql.SetFeatures(context.Background(), enabled)
		ctx = WithDisabledFeatureSet(ctx, disabled)
		ctx = mql.WithFeature(ctx, mql.UploadResourcesData)

		err := ValidateFeatureSet(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "UploadResultsV2")
		assert.Contains(t, err.Error(), "UploadResourcesData")
	})

	t.Run("local opt-out of UploadResultsV2 alone is valid", func(t *testing.T) {
		enabled, disabled := ParseFeatureFlags([]string{"noUploadResultsV2"})
		ctx := mql.SetFeatures(context.Background(), enabled)
		ctx = WithDisabledFeatureSet(ctx, disabled)
		ctx = withServerFeatures(ctx, []string{"UploadResultsV2"})

		require.NoError(t, ValidateFeatureSet(ctx))
	})

	t.Run("default features are valid", func(t *testing.T) {
		ctx := mql.SetFeatures(context.Background(), mql.DefaultFeatures)
		require.NoError(t, ValidateFeatureSet(ctx))
	})
}
