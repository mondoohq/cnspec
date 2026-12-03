// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
)

// filtersHub records which of the two filter methods a scan calls.
type filtersHub struct {
	policy.PolicyHub
	calls []string
}

func (h *filtersHub) GetPolicyFilters(_ context.Context, req *policy.Mrn) (*policy.Mqueries, error) {
	h.calls = append(h.calls, "GetPolicyFilters "+req.Mrn)
	return &policy.Mqueries{Items: []*policy.Mquery{{CodeId: "group"}, {CodeId: "query"}}}, nil
}

func (h *filtersHub) GetPolicyFiltersV2(_ context.Context, req *policy.GetPolicyFiltersV2Req) (*policy.GetPolicyFiltersV2Resp, error) {
	h.calls = append(h.calls, "GetPolicyFiltersV2 "+req.Mrn)
	return &policy.GetPolicyFiltersV2Resp{
		Filters:      []*policy.Mquery{{CodeId: "group"}, {CodeId: "query"}},
		Dependencies: []*policy.FilterDependency{{CodeId: "query", DependsOn: []string{"group"}}},
	}, nil
}

func filtersScanner(features mql.Features) *localAssetScanner {
	return &localAssetScanner{
		services: &policy.LocalServices{},
		job: &AssetJob{
			Ctx:   mql.SetFeatures(context.Background(), features),
			Asset: &inventory.Asset{Mrn: "asset1"},
		},
	}
}

// The server switches PolicyFiltersV2 on for a scope. Without the feature a
// scan must not make the new call at all.
func TestFetchPolicyFilters_FeatureGate(t *testing.T) {
	t.Run("without the feature: GetPolicyFilters, no dependencies", func(t *testing.T) {
		hub := &filtersHub{}
		resp, err := filtersScanner(mql.DefaultFeatures).fetchPolicyFilters(hub)
		require.NoError(t, err)

		assert.Equal(t, []string{"GetPolicyFilters asset1"}, hub.calls)
		assert.Len(t, resp.Filters, 2)
		assert.Empty(t, resp.Dependencies)
	})

	t.Run("with the feature: GetPolicyFiltersV2, with dependencies", func(t *testing.T) {
		hub := &filtersHub{}
		features := append(mql.Features{}, mql.DefaultFeatures...)
		features = append(features, byte(mql.PolicyFiltersV2))
		resp, err := filtersScanner(features).fetchPolicyFilters(hub)
		require.NoError(t, err)

		assert.Equal(t, []string{"GetPolicyFiltersV2 asset1"}, hub.calls)
		assert.Len(t, resp.Filters, 2)
		require.Len(t, resp.Dependencies, 1)
		assert.Equal(t, "query", resp.Dependencies[0].CodeId)
	})

	t.Run("the feature is off by default", func(t *testing.T) {
		assert.False(t, mql.DefaultFeatures.IsActive(mql.PolicyFiltersV2))
	})
}
