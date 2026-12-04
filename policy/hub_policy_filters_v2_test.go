// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy_test

import (
	"context"
	"maps"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/executor"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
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

// One check is in a unix group, one is in a windows group, and one check with
// one filter is in both groups.
const groupFiltersPolicy = `
owner_mrn: //test.sth
policies:
  - uid: group-filters
    name: Group filters
    version: "1.0.0"
    groups:
      - filters: asset.family.contains('unix')
        checks:
          - uid: unix-check
            filters: asset.platform != 'u'
            mql: 1 == 1
          - uid: shared-check-unix
            filters: asset.platform != 's'
            mql: 2 == 2
      - filters: asset.family.contains('windows')
        checks:
          - uid: windows-check
            filters: asset.platform != 'w'
            mql: 3 == 3
          - uid: shared-check-windows
            filters: asset.platform != 's'
            mql: 2 == 2
`

// The local services compute the dependencies from the bundle. The asset is
// Linux, so the windows group does not match.
func TestGetPolicyFiltersV2_Local(t *testing.T) {
	ctx := context.Background()
	const assetMrn = "//test.sth/assets/asset1"
	srv := initResolver(t,
		[]*testAsset{{asset: assetMrn, policies: []string{policyMrn("group-filters")}}},
		[]*policy.Bundle{parseBundle(t, groupFiltersPolicy)})

	resp, err := srv.GetPolicyFiltersV2(ctx, &policy.GetPolicyFiltersV2Req{Mrn: assetMrn})
	require.NoError(t, err)

	mqlOf := map[string]string{}
	for _, f := range resp.Filters {
		mqlOf[f.CodeId] = f.Mql
	}
	mqls := func(codeIDs []string) []string {
		res := make([]string, len(codeIDs))
		for i, id := range codeIDs {
			res[i] = mqlOf[id]
		}
		sort.Strings(res)
		return res
	}
	matchedMqls := func(matched []*policy.Mquery) []string {
		ids := make([]string, len(matched))
		for i, m := range matched {
			ids[i] = m.CodeId
		}
		return mqls(ids)
	}

	t.Run("the same filters as GetPolicyFilters", func(t *testing.T) {
		flat, err := srv.GetPolicyFilters(ctx, &policy.Mrn{Mrn: assetMrn})
		require.NoError(t, err)
		assert.Len(t, resp.Filters, 5)
		assert.ElementsMatch(t, matchedMqls(flat.Items), matchedMqls(resp.Filters))
	})

	dependsOn := map[string][]string{}
	t.Run("each check filter depends on the filter of its groups", func(t *testing.T) {
		got := map[string][]string{}
		for _, d := range resp.Dependencies {
			dependsOn[d.CodeId] = d.DependsOn
			got[mqlOf[d.CodeId]] = mqls(d.DependsOn)
		}
		assert.Equal(t, map[string][]string{
			"asset.platform != 'u'": {"asset.family.contains('unix')"},
			"asset.platform != 'w'": {"asset.family.contains('windows')"},
			"asset.platform != 's'": {"asset.family.contains('unix')", "asset.family.contains('windows')"},
		}, got)
	})

	t.Run("a scan that skips filters resolves to the same execution job", func(t *testing.T) {
		runtime := testutils.LinuxMock()
		all, errs := executor.ExecuteFilterQueries(ctx, runtime, resp.Filters, 5*time.Second)
		require.Empty(t, errs)
		applicable, errs := executor.ExecuteFilterQueriesWithDependencies(ctx, runtime,
			executor.AssetFilters{Filters: resp.Filters, DependsOn: dependsOn}, 5*time.Second)
		require.Empty(t, errs)

		// The windows check's filter is true on this asset. Only the scan
		// without dependencies evaluates it.
		assert.Equal(t, []string{
			"asset.family.contains('unix')", "asset.platform != 's'", "asset.platform != 'u'", "asset.platform != 'w'",
		}, matchedMqls(all))
		assert.Equal(t, []string{
			"asset.family.contains('unix')", "asset.platform != 's'", "asset.platform != 'u'",
		}, matchedMqls(applicable))

		want, err := srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{AssetMrn: assetMrn, AssetFilters: all})
		require.NoError(t, err)
		got, err := srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{AssetMrn: assetMrn, AssetFilters: applicable, PolicyFiltersV2: true})
		require.NoError(t, err)

		require.Len(t, want.ExecutionJob.Queries, 2)
		assert.Equal(t, want.ExecutionJob.Checksum, got.ExecutionJob.Checksum)
		assert.ElementsMatch(t, slices.Collect(maps.Keys(want.ExecutionJob.Queries)), slices.Collect(maps.Keys(got.ExecutionJob.Queries)))
	})
}
