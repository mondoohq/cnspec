// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

func TestProtoConversion(t *testing.T) {
	t.Run("test policy report conversion", func(t *testing.T) {
		yr, err := reportfixture.UbuntuScan()
		require.NoError(t, err)

		report, err := ConvertToProto(yr)
		require.NoError(t, err)

		assert.Equal(t, 1, len(report.Assets))

		assetMrn := "//assets.api.mondoo.app/spaces/test-infallible-taussig-796596/assets/310qEuaqCbVCMU5tGa1HbLx8TZc"
		require.Contains(t, assetMrn, assetMrn)

		asset := report.Assets[assetMrn]
		assert.Equal(t, "ubuntu:24.04", asset.Name)
		assert.Equal(t, "ubuntu", asset.PlatformName)

		assert.Equal(t, 1, len(report.Scores))
		assert.Equal(t, 0, len(report.Errors))
		assert.Equal(t, 1, len(report.Data))

		assert.Equal(t, 53, len(report.Scores[assetMrn].Values))

		score := report.Scores[assetMrn].Values["//policy.api.mondoo.app/queries/mondoo-linux-security-permissions-on-etcgshadow-are-configured"]
		assert.Equal(t, 0, int(score.RiskScore))
		assert.Equal(t, "pass", score.Status)
	})
}

// One string of a target that is not UTF-8 does not keep the report of the scan
// from being written.
func TestProtoConversionInvalidUTF8(t *testing.T) {
	yr := reportfixture.Sample()
	asset := yr.Assets[reportfixture.AssetMrn]
	asset.Name = "web\xff"
	asset.Platform.Name = "ubuntu\xff"
	asset.Labels = map[string]string{"k\xff": "v\xff"}
	yr.Errors = map[string]string{"//assets/other": "cannot read \xff"}

	report, err := ConvertToProto(yr)
	require.NoError(t, err)
	_, err = report.ToJSON()
	require.NoError(t, err)
	got := report.Assets[reportfixture.AssetMrn]
	assert.Equal(t, "web\uFFFD", got.Name)
	assert.Equal(t, map[string]string{"k\uFFFD": "v\uFFFD"}, got.Labels)
	assert.Equal(t, "web\xff", asset.Name, "the scan's asset stays as it is")
}
