// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/discovery"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

// activityRecorder is a resolver that syncs every asset it is given and
// records ReportAssetActivityStarted.
type activityRecorder struct {
	policy.PolicyResolver
	got chan *policy.ReportAssetActivityStartedReq
	err error
}

func newActivityRecorder() *activityRecorder {
	return &activityRecorder{got: make(chan *policy.ReportAssetActivityStartedReq, 10)}
}

func (r *activityRecorder) SynchronizeAssets(_ context.Context, req *policy.SynchronizeAssetsReq) (*policy.SynchronizeAssetsResp, error) {
	resp := &policy.SynchronizeAssetsResp{Details: map[string]*policy.SynchronizeAssetsRespAssetDetail{}}
	for _, a := range req.List {
		resp.Details[a.Name] = &policy.SynchronizeAssetsRespAssetDetail{
			PlatformMrn: "//platformid/" + a.Name,
			AssetMrn:    req.SpaceMrn + "/assets/" + a.Name,
		}
		// The platform also answers for the related assets it synced along.
		for _, related := range a.RelatedAssets { //nolint:staticcheck // SA1019: the network provider still sets it.
			resp.Details[related.Name] = &policy.SynchronizeAssetsRespAssetDetail{
				PlatformMrn: "//platformid/" + related.Name,
				AssetMrn:    req.SpaceMrn + "/assets/" + related.Name,
			}
		}
	}
	return resp, nil
}

func (r *activityRecorder) ReportAssetActivityStarted(_ context.Context, req *policy.ReportAssetActivityStartedReq) (*policy.ReportAssetActivityStartedResp, error) {
	r.got <- req
	return &policy.ReportAssetActivityStartedResp{Updated: int32(len(req.AssetMrns))}, r.err
}

func (r *activityRecorder) next(t *testing.T) *policy.ReportAssetActivityStartedReq {
	t.Helper()
	select {
	case req := <-r.got:
		return req
	case <-time.After(5 * time.Second):
		t.Fatal("no ReportAssetActivityStarted call")
		return nil
	}
}

func TestReportAssetActivityStartedSendsAnAgentStart(t *testing.T) {
	r := newActivityRecorder()
	reportAssetActivityStarted(context.Background(), r, "//spaces/s", []string{"//spaces/s/assets/a"},
		policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_SCHEDULED)

	req := r.next(t)
	assert.Equal(t, "//spaces/s", req.SpaceMrn)
	assert.Equal(t, []string{"//spaces/s/assets/a"}, req.AssetMrns)
	assert.Equal(t, policy.AssetActivityKind_ASSET_ACTIVITY_KIND_AGENT, req.Kind)
	assert.Equal(t, policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_SCHEDULED, req.Trigger)

	// Nothing synced, nothing to report.
	reportAssetActivityStarted(context.Background(), r, "//spaces/s", nil, 0)
	assert.Empty(t, r.got)

	// A server that predates the RPC: nothing to do, and nothing panics.
	r.err = errors.New("not found")
	reportAssetActivityStarted(context.Background(), r, "//spaces/s", []string{"//spaces/s/assets/a"}, 0)
	r.next(t)
}

// syncedAsset is a tracked asset the activityRecorder's sync answers for.
func syncedAsset(name string, related ...*inventory.Asset) *discovery.TrackedAsset {
	return &discovery.TrackedAsset{
		Asset: &inventory.Asset{
			Name:          name,
			PlatformIds:   []string{"//platformid/" + name},
			Connections:   []*inventory.Config{{Type: "mock"}},
			RelatedAssets: related, //nolint:staticcheck // SA1019: the network provider still sets it.
		},
		Runtime: testutils.LinuxMock().(*providers.Runtime),
	}
}

// The start report carries the MRNs the sync gave the batch's assets, with the
// scanner's trigger.
func TestSyncBatchReportsTheSyncedAssets(t *testing.T) {
	r := newActivityRecorder()
	services := &policy.Services{PolicyResolver: r}
	batch := []*discovery.TrackedAsset{syncedAsset("a"), syncedAsset("b")}

	err := syncBatchWithUpstream(context.Background(), batch, services, "//spaces/s", nil,
		policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_AD_HOC, nil)
	require.NoError(t, err)

	req := r.next(t)
	assert.ElementsMatch(t, []string{"//spaces/s/assets/a", "//spaces/s/assets/b"}, req.AssetMrns)
	assert.Equal(t, policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_AD_HOC, req.Trigger)
}

// A related asset is synced but not scanned: no results ever land on it, so a
// start reported for it would never end.
func TestSyncBatchDoesNotReportRelatedAssets(t *testing.T) {
	r := newActivityRecorder()
	batch := []*discovery.TrackedAsset{
		syncedAsset("www.example.com", &inventory.Asset{Name: "example.com"}),
	}

	err := syncBatchWithUpstream(context.Background(), batch, &policy.Services{PolicyResolver: r}, "//spaces/s", nil,
		policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_SCHEDULED, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"//spaces/s/assets/www.example.com"}, r.next(t).AssetMrns)
}

func TestWithActivityTriggerLastOptionWins(t *testing.T) {
	s := NewLocalScanner(
		WithActivityTrigger(policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_AD_HOC),
		WithActivityTrigger(policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_SCHEDULED),
	)
	assert.Equal(t, policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_SCHEDULED, s.activityTrigger)
}
