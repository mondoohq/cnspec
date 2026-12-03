// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
)

var errStopAfterFilters = errors.New("stop the scan after it asked for the filters")

// filtersUpstream is an upstream that records which of the two filter methods
// a scan calls, and then stops the scan.
type filtersUpstream struct {
	policy.PolicyHub
	calls []string
}

func (h *filtersUpstream) GetPolicyFilters(_ context.Context, req *policy.Mrn) (*policy.Mqueries, error) {
	h.calls = append(h.calls, "GetPolicyFilters "+req.Mrn)
	return nil, errStopAfterFilters
}

func (h *filtersUpstream) GetPolicyFiltersV2(_ context.Context, req *policy.GetPolicyFiltersV2Req) (*policy.GetPolicyFiltersV2Resp, error) {
	h.calls = append(h.calls, "GetPolicyFiltersV2 "+req.Mrn)
	return nil, errStopAfterFilters
}

func filtersScanner(features mql.Features, hub policy.PolicyHub) *localAssetScanner {
	return &localAssetScanner{
		services: &policy.LocalServices{Upstream: &policy.Services{PolicyHub: hub}},
		job: &AssetJob{
			Ctx:   mql.SetFeatures(context.Background(), features),
			Asset: &inventory.Asset{Mrn: "asset1"},
		},
	}
}

// The server switches PolicyFiltersV2 on for a scope. Without the feature a
// scan must not make the new call at all.
func TestRunPolicy_PolicyFiltersV2FeatureGate(t *testing.T) {
	t.Run("without the feature a scan calls GetPolicyFilters only", func(t *testing.T) {
		hub := &filtersUpstream{}
		_, err := filtersScanner(mql.DefaultFeatures, hub).runPolicy()
		require.ErrorIs(t, err, errStopAfterFilters)
		assert.Equal(t, []string{"GetPolicyFilters asset1"}, hub.calls)
	})

	t.Run("with the feature a scan calls GetPolicyFiltersV2 only", func(t *testing.T) {
		hub := &filtersUpstream{}
		features := append(mql.Features{}, mql.DefaultFeatures...)
		features = append(features, byte(mql.PolicyFiltersV2))
		_, err := filtersScanner(features, hub).runPolicy()
		require.ErrorIs(t, err, errStopAfterFilters)
		assert.Equal(t, []string{"GetPolicyFiltersV2 asset1"}, hub.calls)
	})

	t.Run("the feature is off by default", func(t *testing.T) {
		assert.False(t, mql.DefaultFeatures.IsActive(mql.PolicyFiltersV2))
	})
}

// dependenciesUpstream answers GetPolicyFiltersV2 with one dependency.
type dependenciesUpstream struct {
	policy.PolicyHub
}

func (dependenciesUpstream) GetPolicyFiltersV2(context.Context, *policy.GetPolicyFiltersV2Req) (*policy.GetPolicyFiltersV2Resp, error) {
	return &policy.GetPolicyFiltersV2Resp{
		Filters:      []*policy.Mquery{{CodeId: "group"}, {CodeId: "query"}},
		Dependencies: []*policy.FilterDependency{{CodeId: "query", DependsOn: []string{"group"}}},
	}, nil
}

func TestPolicyFiltersV2_Dependencies(t *testing.T) {
	s := filtersScanner(mql.DefaultFeatures, dependenciesUpstream{})
	filters, err := s.policyFiltersV2(s.services)
	require.NoError(t, err)

	assert.Len(t, filters.Filters, 2)
	assert.Equal(t, map[string][]string{"query": {"group"}}, filters.DependsOn)
}
