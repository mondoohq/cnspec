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
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
)

func TestVulnResultHintsTakeForgets(t *testing.T) {
	var h vulnResultHints
	h.record("//assets/a", policy.VulnResultState_VULN_RESULT_STATE_UNSUPPORTED)

	assert.Equal(t, policy.VulnResultState_VULN_RESULT_STATE_UNSUPPORTED, h.take("//assets/a"))
	assert.Equal(t, policy.VulnResultState_VULN_RESULT_STATE_UNSPECIFIED, h.take("//assets/a"),
		"a hint is used once")
	assert.Equal(t, policy.VulnResultState_VULN_RESULT_STATE_UNSPECIFIED, h.take("//assets/other"))
}

// UNSPECIFIED is what a server that predates the field sends: nothing is
// kept, so the scan asks after the upload as before.
func TestVulnResultHintsKeepNothingForUnspecified(t *testing.T) {
	var h vulnResultHints
	h.record("//assets/a", policy.VulnResultState_VULN_RESULT_STATE_UNSPECIFIED)
	h.record("", policy.VulnResultState_VULN_RESULT_STATE_UNSUPPORTED)

	n := 0
	h.states.Range(func(_, _ any) bool { n++; return true })
	assert.Zero(t, n)
}

func TestVulnResultHintsNil(t *testing.T) {
	var h *vulnResultHints
	h.record("//assets/a", policy.VulnResultState_VULN_RESULT_STATE_UNSUPPORTED)
	assert.Equal(t, policy.VulnResultState_VULN_RESULT_STATE_UNSPECIFIED, h.take("//assets/a"))
}

// unsupportedSync answers SynchronizeAssets like activityRecorder, and says
// that the asset named "k8s-pod" can never have a vulnerability report.
type unsupportedSync struct {
	*activityRecorder
}

func (r unsupportedSync) SynchronizeAssets(ctx context.Context, req *policy.SynchronizeAssetsReq) (*policy.SynchronizeAssetsResp, error) {
	resp, err := r.activityRecorder.SynchronizeAssets(ctx, req)
	if err != nil {
		return nil, err
	}
	if d, ok := resp.Details["k8s-pod"]; ok {
		d.VulnResult = policy.VulnResultState_VULN_RESULT_STATE_UNSUPPORTED
	}
	return resp, nil
}

func TestSyncBatchRecordsTheVulnResultState(t *testing.T) {
	r := unsupportedSync{newActivityRecorder()}
	services := &policy.Services{PolicyResolver: r}
	batch := []*discovery.TrackedAsset{
		{Asset: &inventory.Asset{Name: "k8s-pod"}},
		{Asset: &inventory.Asset{Name: "debian"}},
	}

	var hints vulnResultHints
	err := syncBatchWithUpstream(context.Background(), batch, services, "//spaces/s", nil,
		policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_AD_HOC, &hints, nil)
	require.NoError(t, err)
	r.next(t)

	assert.Equal(t, policy.VulnResultState_VULN_RESULT_STATE_UNSUPPORTED, hints.take("//spaces/s/assets/k8s-pod"))
	assert.Equal(t, policy.VulnResultState_VULN_RESULT_STATE_UNSPECIFIED, hints.take("//spaces/s/assets/debian"),
		"an asset the platform says nothing about is asked for after its upload")
}
