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
			// The filters of these tests name no providers, so the scan asks
			// for the requirements of the job. This job has none.
			providers: &jobProviders{requirementsDone: true},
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

// requestUpstream records the request of GetPolicyFiltersV2 and then stops
// the scan.
type requestUpstream struct {
	policy.PolicyHub
	req *policy.GetPolicyFiltersV2Req
}

func (h *requestUpstream) GetPolicyFiltersV2(_ context.Context, req *policy.GetPolicyFiltersV2Req) (*policy.GetPolicyFiltersV2Resp, error) {
	h.req = req
	return nil, errStopAfterFilters
}

// A scan asks the service for every filter only when the user set
// MONDOO_CLIENT_SIDE_FILTERS.
func TestMatchingFiltersV2_ClientSideFilters(t *testing.T) {
	t.Run("without the variable the service can leave filters out", func(t *testing.T) {
		t.Setenv(ClientSideFiltersEnv, "")
		hub := &requestUpstream{}
		s := filtersScanner(mql.DefaultFeatures, hub)
		_, err := s.matchingFiltersV2(s.services, 5*time.Second)
		require.ErrorIs(t, err, errStopAfterFilters)
		assert.Equal(t, "asset1", hub.req.Mrn)
		assert.False(t, hub.req.ClientSideFilters)
	})

	t.Run("with the variable the scan asks for every filter", func(t *testing.T) {
		t.Setenv(ClientSideFiltersEnv, "1")
		hub := &requestUpstream{}
		s := filtersScanner(mql.DefaultFeatures, hub)
		_, err := s.matchingFiltersV2(s.services, 5*time.Second)
		require.ErrorIs(t, err, errStopAfterFilters)
		assert.Equal(t, "asset1", hub.req.Mrn)
		assert.True(t, hub.req.ClientSideFilters)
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

// A scan with the feature reports filter errors with the text of
// UpdateFilters, which a scan without the feature uses.
func TestMultipleErrors(t *testing.T) {
	assert.NoError(t, multipleErrors(nil))

	err := multipleErrors([]error{errors.New("first"), errors.New("second")})
	require.Error(t, err)
	assert.Equal(t, "received multiple errors: first\nsecond\n", err.Error())
}
