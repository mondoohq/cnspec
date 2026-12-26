// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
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

// An asset without an MRN is listed under a name from the target. Its error has
// to be found under the same key as the asset: that is how a bill of materials
// tells a failed asset from one without software.
func TestProtoConversionAssetKeys(t *testing.T) {
	yr := reportfixture.Sample()
	names := []string{"web\xff", "web\xfe", "web\uFFFD", `C:\new\temp`}
	yr.Errors = map[string]string{}
	for _, name := range names {
		yr.Assets[name] = &inventory.Asset{Name: name}
		yr.Errors[name] = "cannot connect"
	}

	report, err := ConvertToProto(yr)
	require.NoError(t, err)
	_, err = report.ToJSON()
	require.NoError(t, err)

	require.Len(t, report.Errors, len(names))
	require.Len(t, report.Assets, len(names)+1)
	for key := range report.Errors {
		assert.Contains(t, report.Assets, key)
	}
	assert.Contains(t, report.Errors, "web\uFFFD", "a valid name keeps its key")
	assert.Contains(t, report.Errors, "web\uFFFD (2)")
	assert.Contains(t, report.Errors, "web\uFFFD (3)")
	assert.Contains(t, report.Errors, `C:\new\temp`, "a backslash is not an escape sequence")
}

// The scores of an asset are found under the same key as the asset and its data.
func TestProtoConversionScoreKeys(t *testing.T) {
	yr, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	require.Len(t, yr.Reports, 1)
	id, key := "web\xff", "web\uFFFD"
	for mrn, report := range yr.Reports {
		report.Scores[id] = report.Scores[mrn]
		delete(report.Scores, mrn)
		yr.Assets = map[string]*inventory.Asset{id: yr.Assets[mrn]}
		yr.Reports = map[string]*policy.Report{id: report}
		yr.ResolvedPolicies = map[string]*policy.ResolvedPolicy{id: yr.ResolvedPolicies[mrn]}
	}

	report, err := ConvertToProto(yr)
	require.NoError(t, err)
	_, err = report.ToJSON()
	require.NoError(t, err)

	assert.Contains(t, report.Assets, key)
	assert.Contains(t, report.Data, key)
	require.Contains(t, report.Scores, key)
	assert.Len(t, report.Scores, 1)
	assert.Len(t, report.Scores[key].Values, 53, "as many scores as under a valid key")
	assert.Contains(t, report.Scores[key].Values, key, "the asset's own score")
}
