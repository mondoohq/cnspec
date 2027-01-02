// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/discovery"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

// notRoutedSync answers SynchronizeAssets like an organization whose routing
// rules place none of the assets, for the given reason.
type notRoutedSync struct {
	*activityRecorder
	reason policy.AssetNotRoutedReason
}

func (r notRoutedSync) SynchronizeAssets(_ context.Context, req *policy.SynchronizeAssetsReq) (*policy.SynchronizeAssetsResp, error) {
	resp := &policy.SynchronizeAssetsResp{Details: map[string]*policy.SynchronizeAssetsRespAssetDetail{}}
	for _, a := range req.List {
		for _, id := range a.PlatformIds {
			resp.Details[id] = &policy.SynchronizeAssetsRespAssetDetail{PlatformMrn: id, NotRouted: r.reason}
		}
	}
	return resp, nil
}

// An asset the platform placed in no space fails with the reason and its code,
// from the sync to the report.
func TestNotRoutedAssetReportsTheReason(t *testing.T) {
	const platformID = "//platformid.api.mondoo.app/machineid/1"
	for name, tc := range map[string]struct {
		reason policy.AssetNotRoutedReason
		code   string
		msg    string
	}{
		"no rule": {
			policy.AssetNotRoutedReason_ASSET_NOT_ROUTED_REASON_NO_RULE,
			"no_routing_rule", "no asset routing rule matched this asset",
		},
		"space missing": {
			policy.AssetNotRoutedReason_ASSET_NOT_ROUTED_REASON_SPACE_MISSING,
			"routing_space_missing", "a space that no longer exists",
		},
		"a server that gives no reason": {
			policy.AssetNotRoutedReason_ASSET_NOT_ROUTED_REASON_UNSPECIFIED,
			"", "asset MRN is required to run the scan",
		},
	} {
		t.Run(name, func(t *testing.T) {
			services := &policy.Services{PolicyResolver: notRoutedSync{newActivityRecorder(), tc.reason}}
			asset := &inventory.Asset{
				Name:        "laptop",
				PlatformIds: []string{platformID},
				Connections: []*inventory.Config{{Type: "mock"}},
			}
			tracked := &discovery.TrackedAsset{Asset: asset, Runtime: testutils.LinuxMock().(*providers.Runtime)}

			var notRouted notRoutedReasons
			require.NoError(t, syncBatchWithUpstream(context.Background(), []*discovery.TrackedAsset{tracked}, services,
				"//organizations/o", nil, policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_AD_HOC, nil, &notRouted))
			require.Empty(t, asset.Mrn)

			_, err := (&LocalScanner{}).runMotorizedAsset(&AssetJob{Asset: asset, notRouted: notRouted.of(asset.PlatformIds)})
			require.ErrorContains(t, err, tc.msg)

			reporter := NewAggregateReporter()
			reporter.AddScanError(asset, err)
			full := reporter.Reports().GetFull()
			assert.Contains(t, full.Errors[""], tc.msg)
			assert.Equal(t, tc.code, full.ErrorCodes[""])
			if tc.code == "" {
				assert.Nil(t, full.ErrorCodes)
			}
		})
	}
}
