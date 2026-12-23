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
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/vault"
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

// The start report carries exactly the MRNs the sync handed back, with the
// scanner's trigger.
func TestSyncBatchReportsTheSyncedAssets(t *testing.T) {
	r := newActivityRecorder()
	services := &policy.Services{PolicyResolver: r}
	batch := []*discovery.TrackedAsset{
		{Asset: &inventory.Asset{Name: "a"}},
		{Asset: &inventory.Asset{Name: "b"}},
	}

	err := syncBatchWithUpstream(context.Background(), batch, services, "//spaces/s", nil,
		policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_AD_HOC, nil)
	require.NoError(t, err)

	req := r.next(t)
	assert.ElementsMatch(t, []string{"//spaces/s/assets/a", "//spaces/s/assets/b"}, req.AssetMrns)
	assert.Equal(t, policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_AD_HOC, req.Trigger)
}

func TestWithActivityTriggerLastOptionWins(t *testing.T) {
	s := NewLocalScanner(
		WithActivityTrigger(policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_AD_HOC),
		WithActivityTrigger(policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_SCHEDULED),
	)
	assert.Equal(t, policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_SCHEDULED, s.activityTrigger)
}

// syncRecorder keeps the last SynchronizeAssets request.
type syncRecorder struct {
	*activityRecorder
	req *policy.SynchronizeAssetsReq
}

func (r *syncRecorder) SynchronizeAssets(ctx context.Context, req *policy.SynchronizeAssetsReq) (*policy.SynchronizeAssetsResp, error) {
	r.req = req
	return r.activityRecorder.SynchronizeAssets(ctx, req)
}

// The platform identifies assets by their platform ids; it never connects to
// them, while the scan goes on using the same asset and its credentials.
func TestSyncBatchLeavesOutConnectionCredentials(t *testing.T) {
	asset := &inventory.Asset{
		Name: "a",
		// Not the id in the response, so the sync needs no runtime to update.
		PlatformIds: []string{"//platformid/other"},
		Connections: []*inventory.Config{{
			Type: "ssh", Host: "a.example.com",
			Credentials: []*vault.Credential{{Type: vault.CredentialType_password, User: "me", Secret: []byte("s3cret")}},
		}},
	}
	r := &syncRecorder{activityRecorder: newActivityRecorder()}
	batch := []*discovery.TrackedAsset{{Asset: asset}}
	require.NoError(t, syncBatchWithUpstream(context.Background(), batch, &policy.Services{PolicyResolver: r},
		"//spaces/s", nil, policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_AD_HOC, nil))

	require.Len(t, r.req.List, 1)
	require.Len(t, r.req.List[0].Connections, 1)
	assert.Equal(t, "a.example.com", r.req.List[0].Connections[0].Host)
	assert.Empty(t, r.req.List[0].Connections[0].Credentials)
	assert.Len(t, asset.Connections[0].Credentials, 1)
}
