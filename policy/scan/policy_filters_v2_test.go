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
	"go.mondoo.com/cnspec/internal/datalakes/inmemory"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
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

// dependenciesUpstream answers GetPolicyFiltersV2 with a filter that depends
// on a group filter that does not match.
type dependenciesUpstream struct {
	policy.PolicyHub
}

func (dependenciesUpstream) GetPolicyFiltersV2(context.Context, *policy.GetPolicyFiltersV2Req) (*policy.GetPolicyFiltersV2Resp, error) {
	return &policy.GetPolicyFiltersV2Resp{
		Filters: []*policy.Mquery{
			{CodeId: "other-group", Mql: "1 == 1"},
			{CodeId: "group", Mql: "1 == 2"},
			{CodeId: "query", Mql: "2 == 2"},
		},
		Dependencies: []*policy.FilterDependency{{CodeId: "query", DependsOn: []string{"group"}}},
	}, nil
}

func TestMatchingFiltersV2_Dependencies(t *testing.T) {
	s := filtersScanner(mql.DefaultFeatures, dependenciesUpstream{})
	s.Runtime = testutils.LinuxMock()

	matching, err := s.matchingFiltersV2(s.services, 5*time.Second)
	require.NoError(t, err)

	// "query" is true, but its group did not match, so it did not run.
	require.Len(t, matching, 1)
	assert.Equal(t, "other-group", matching[0].CodeId)
}

// resolveUpstream answers the filter methods, records the resolve request and
// then stops the scan.
type resolveUpstream struct {
	policy.PolicyHub
	policy.PolicyResolver
	resolveReq *policy.UpdateAssetJobsReq
}

func (*resolveUpstream) GetPolicyFilters(context.Context, *policy.Mrn) (*policy.Mqueries, error) {
	return &policy.Mqueries{Items: []*policy.Mquery{{CodeId: "group", Mql: "1 == 1"}}}, nil
}

func (*resolveUpstream) GetPolicyFiltersV2(context.Context, *policy.GetPolicyFiltersV2Req) (*policy.GetPolicyFiltersV2Resp, error) {
	return &policy.GetPolicyFiltersV2Resp{Filters: []*policy.Mquery{{CodeId: "group", Mql: "1 == 1"}}}, nil
}

func (u *resolveUpstream) ResolveAndUpdateJobs(_ context.Context, req *policy.UpdateAssetJobsReq) (*policy.ResolvedPolicy, error) {
	u.resolveReq = req
	return nil, errStopAfterFilters
}

func resolveRequestOf(t *testing.T, features mql.Features) *policy.UpdateAssetJobsReq {
	t.Helper()
	runtime := testutils.LinuxMock()
	_, services, err := inmemory.NewServices(runtime)
	require.NoError(t, err)
	upstream := &resolveUpstream{}
	services.Upstream = &policy.Services{PolicyHub: upstream, PolicyResolver: upstream}

	s := filtersScanner(features, upstream)
	s.services = services
	s.Runtime = runtime
	_, err = s.runPolicy()
	require.ErrorIs(t, err, errStopAfterFilters)
	require.NotNil(t, upstream.resolveReq)
	return upstream.resolveReq
}

// A scan that got its filters from GetPolicyFiltersV2 asks for a resolution
// with the V2 filter rules. A scan without the feature must not.
func TestRunPolicy_ResolvesWithTheRulesOfItsFilters(t *testing.T) {
	t.Run("without the feature", func(t *testing.T) {
		req := resolveRequestOf(t, mql.DefaultFeatures)
		assert.False(t, req.PolicyFiltersV2)
		assert.Len(t, req.AssetFilters, 1)
	})

	t.Run("with the feature", func(t *testing.T) {
		features := append(mql.Features{}, mql.DefaultFeatures...)
		features = append(features, byte(mql.PolicyFiltersV2))
		req := resolveRequestOf(t, features)
		assert.True(t, req.PolicyFiltersV2)
		assert.Len(t, req.AssetFilters, 1)
	})
}
