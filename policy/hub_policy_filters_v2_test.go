// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/ranger-rpc/codes"
	"go.mondoo.com/ranger-rpc/status"
)

// assetFiltersUpstream is an upstream PolicyHub of which only the two filter
// methods are used.
type assetFiltersUpstream struct {
	policy.PolicyHub
	getAssetFilters func() (*policy.GetPolicyFiltersV2Resp, error)
	policyFilters   *policy.Mqueries
}

func (u *assetFiltersUpstream) GetPolicyFiltersV2(context.Context, *policy.GetPolicyFiltersV2Req) (*policy.GetPolicyFiltersV2Resp, error) {
	return u.getAssetFilters()
}

func (u *assetFiltersUpstream) GetPolicyFilters(context.Context, *policy.Mrn) (*policy.Mqueries, error) {
	return u.policyFilters, nil
}

func TestGetPolicyFiltersV2_Upstream(t *testing.T) {
	ctx := context.Background()
	flat := &policy.Mqueries{Items: []*policy.Mquery{{CodeId: "group", Mql: "1 == 1"}, {CodeId: "query", Mql: "2 == 2"}}}

	servicesWith := func(getAssetFilters func() (*policy.GetPolicyFiltersV2Resp, error)) *policy.LocalServices {
		srv := overlayServices(t)
		srv.Upstream = &policy.Services{PolicyHub: &assetFiltersUpstream{getAssetFilters: getAssetFilters, policyFilters: flat}}
		return srv
	}

	t.Run("an upstream with the method answers with dependencies", func(t *testing.T) {
		want := &policy.GetPolicyFiltersV2Resp{
			Filters:      flat.Items,
			Dependencies: []*policy.FilterDependency{{CodeId: "query", DependsOn: []string{"group"}}},
		}
		srv := servicesWith(func() (*policy.GetPolicyFiltersV2Resp, error) { return want, nil })

		got, err := srv.GetPolicyFiltersV2(ctx, &policy.GetPolicyFiltersV2Req{Mrn: "asset1"})
		require.NoError(t, err)
		assert.Same(t, want, got)
	})

	// An upstream from before this method answers an unknown method with
	// NotFound. The filters then come from GetPolicyFilters, all unconditional.
	for _, code := range []codes.Code{codes.NotFound, codes.Unimplemented} {
		t.Run("an upstream without the method: "+code.String(), func(t *testing.T) {
			srv := servicesWith(func() (*policy.GetPolicyFiltersV2Resp, error) {
				return nil, status.Error(code, "method not defined")
			})

			got, err := srv.GetPolicyFiltersV2(ctx, &policy.GetPolicyFiltersV2Req{Mrn: "asset1"})
			require.NoError(t, err)
			assert.Equal(t, flat.Items, got.Filters)
			assert.Empty(t, got.Dependencies)
		})
	}

	t.Run("another upstream error is returned", func(t *testing.T) {
		srv := servicesWith(func() (*policy.GetPolicyFiltersV2Resp, error) {
			return nil, status.Error(codes.PermissionDenied, "no")
		})

		_, err := srv.GetPolicyFiltersV2(ctx, &policy.GetPolicyFiltersV2Req{Mrn: "asset1"})
		require.Error(t, err)
		assert.Equal(t, codes.PermissionDenied, status.Code(err))
	})

	t.Run("a request without an MRN is rejected", func(t *testing.T) {
		_, err := overlayServices(t).GetPolicyFiltersV2(ctx, &policy.GetPolicyFiltersV2Req{})
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})
}

func TestGetPolicyFiltersV2_Local(t *testing.T) {
	ctx := context.Background()
	srv := overlayServices(t)
	_, err := srv.SetBundle(ctx, parseBundle(t, overlayBasePolicy))
	require.NoError(t, err)

	want, err := srv.GetPolicyFilters(ctx, &policy.Mrn{Mrn: "//policy.api.mondoo.app/policies/mondoo-aws-security"})
	require.NoError(t, err)
	require.NotEmpty(t, want.Items)

	got, err := srv.GetPolicyFiltersV2(ctx, &policy.GetPolicyFiltersV2Req{Mrn: "//policy.api.mondoo.app/policies/mondoo-aws-security"})
	require.NoError(t, err)
	assert.Len(t, got.Filters, len(want.Items))
	assert.Empty(t, got.Dependencies, "local services evaluate every filter")
}
