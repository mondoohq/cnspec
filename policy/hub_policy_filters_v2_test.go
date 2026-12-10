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
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
	"go.mondoo.com/ranger-rpc/codes"
	"go.mondoo.com/ranger-rpc/status"
)

// policyFiltersV2Upstream is an upstream PolicyHub that answers
// GetPolicyFiltersV2.
type policyFiltersV2Upstream struct {
	policy.PolicyHub
	resp *policy.GetPolicyFiltersV2Resp
	err  error
}

func (u *policyFiltersV2Upstream) GetPolicyFiltersV2(context.Context, *policy.GetPolicyFiltersV2Req) (*policy.GetPolicyFiltersV2Resp, error) {
	return u.resp, u.err
}

func servicesWithUpstream(t *testing.T, hub policy.PolicyHub) *policy.LocalServices {
	srv := overlayServices(t)
	srv.Upstream = &policy.Services{PolicyHub: hub}
	return srv
}

// With an upstream, the answer and the error of the upstream are returned as
// they are, as for the other methods of the hub.
func TestGetPolicyFiltersV2_Upstream(t *testing.T) {
	ctx := context.Background()

	t.Run("the answer of the upstream is returned", func(t *testing.T) {
		want := &policy.GetPolicyFiltersV2Resp{
			Filters:      []*policy.Mquery{{CodeId: "group", Mql: "1 == 1"}, {CodeId: "query", Mql: "2 == 2"}},
			Dependencies: []*policy.FilterDependency{{CodeId: "query", DependsOn: []string{"group"}}},
		}
		srv := servicesWithUpstream(t, &policyFiltersV2Upstream{resp: want})

		got, err := srv.GetPolicyFiltersV2(ctx, &policy.GetPolicyFiltersV2Req{Mrn: "asset1"})
		require.NoError(t, err)
		assert.Same(t, want, got)
	})

	t.Run("the error of the upstream is returned", func(t *testing.T) {
		for _, code := range []codes.Code{codes.NotFound, codes.PermissionDenied} {
			srv := servicesWithUpstream(t, &policyFiltersV2Upstream{err: status.Error(code, "no")})

			_, err := srv.GetPolicyFiltersV2(ctx, &policy.GetPolicyFiltersV2Req{Mrn: "asset1"})
			require.Error(t, err)
			assert.Equal(t, code, status.Code(err))
		}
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

	t.Run("each check filter depends on the filter of its groups", func(t *testing.T) {
		got := map[string][]string{}
		for _, d := range resp.Dependencies {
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
		applicable, errs := executor.ExecuteFilterQueriesWithDependencies(ctx, runtime, resp, 5*time.Second)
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
		got, err := srv.ResolveAndUpdateJobs(mql.WithFeature(ctx, mql.PolicyFiltersV2), &policy.UpdateAssetJobsReq{AssetMrn: assetMrn, AssetFilters: applicable})
		require.NoError(t, err)

		require.Len(t, want.ExecutionJob.Queries, 2)
		assert.Equal(t, want.ExecutionJob.Checksum, got.ExecutionJob.Checksum)
		assert.ElementsMatch(t, slices.Collect(maps.Keys(want.ExecutionJob.Queries)), slices.Collect(maps.Keys(got.ExecutionJob.Queries)))
	})
}

// One group has a filter for unix and one for windows. Each platform check
// names the group filter it depends on. The third check names none, so it
// depends on both. A check filter that names a group filter must imply it:
// then a client that skips it, because the named filter is false, gets the
// same result as a client that runs every filter.
const dependsOnPolicy = `
owner_mrn: //test.sth
policies:
  - uid: depends-on
    name: Depends on
    version: "1.0.0"
    groups:
      - filters:
          - uid: unix
            mql: asset.family.contains('unix')
          - uid: windows
            mql: asset.family.contains('windows')
        checks:
          - uid: unix-check
            filters:
              - mql: asset.family.contains('unix') && asset.platform != 'u'
                depends_on: [unix]
            mql: 1 == 1
          - uid: windows-check
            filters:
              - mql: asset.family.contains('windows') && asset.platform != 'w'
                depends_on: [windows]
            mql: 2 == 2
          - uid: any-check
            filters: asset.platform != 'a'
            mql: 3 == 3
`

// The asset is Linux, so the windows filter does not match, and the filter of
// the windows check does not run.
func TestGetPolicyFiltersV2_DependsOn(t *testing.T) {
	ctx := context.Background()
	const assetMrn = "//test.sth/assets/asset1"
	srv := initResolver(t,
		[]*testAsset{{asset: assetMrn, policies: []string{policyMrn("depends-on")}}},
		[]*policy.Bundle{parseBundle(t, dependsOnPolicy)})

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

	t.Run("a check filter depends on the group filters it names", func(t *testing.T) {
		got := map[string][]string{}
		for _, d := range resp.Dependencies {
			got[mqlOf[d.CodeId]] = mqls(d.DependsOn)
		}
		assert.Equal(t, map[string][]string{
			"asset.family.contains('unix') && asset.platform != 'u'":    {"asset.family.contains('unix')"},
			"asset.family.contains('windows') && asset.platform != 'w'": {"asset.family.contains('windows')"},
			"asset.platform != 'a'": {"asset.family.contains('unix')", "asset.family.contains('windows')"},
		}, got)
	})

	t.Run("a scan that skips filters resolves to the same execution job", func(t *testing.T) {
		runtime := testutils.LinuxMock()
		all, errs := executor.ExecuteFilterQueries(ctx, runtime, resp.Filters, 5*time.Second)
		require.Empty(t, errs)
		applicable, errs := executor.ExecuteFilterQueriesWithDependencies(ctx, runtime, resp, 5*time.Second)
		require.Empty(t, errs)

		assert.Equal(t, []string{
			"asset.family.contains('unix')", "asset.family.contains('unix') && asset.platform != 'u'", "asset.platform != 'a'",
		}, matchedMqls(applicable))

		want, err := srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{AssetMrn: assetMrn, AssetFilters: all})
		require.NoError(t, err)
		got, err := srv.ResolveAndUpdateJobs(mql.WithFeature(ctx, mql.PolicyFiltersV2), &policy.UpdateAssetJobsReq{AssetMrn: assetMrn, AssetFilters: applicable})
		require.NoError(t, err)

		require.Len(t, want.ExecutionJob.Queries, 2)
		assert.Equal(t, want.ExecutionJob.Checksum, got.ExecutionJob.Checksum)
	})
}
