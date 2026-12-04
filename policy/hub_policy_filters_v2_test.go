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
		got, err := srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{AssetMrn: assetMrn, AssetFilters: applicable})
		require.NoError(t, err)

		require.Len(t, want.ExecutionJob.Queries, 2)
		assert.Equal(t, want.ExecutionJob.Checksum, got.ExecutionJob.Checksum)
		assert.ElementsMatch(t, slices.Collect(maps.Keys(want.ExecutionJob.Queries)), slices.Collect(maps.Keys(got.ExecutionJob.Queries)))
	})
}

// sameResolution runs the asset filters of the policy twice on a Linux asset,
// once all of them and once by their dependencies, and resolves both results.
// A scan that skips filters must not lose a check, and it must fail or
// succeed like a scan that evaluates every filter.
func sameResolution(t *testing.T, bundle string, wantQueries int) {
	t.Helper()
	ctx := context.Background()
	assetMrn := "//test.sth/assets/" + t.Name()
	srv := initResolver(t,
		[]*testAsset{{asset: assetMrn, policies: []string{policyMrn("policy-one")}}},
		[]*policy.Bundle{parseBundle(t, bundle)})

	resp, err := srv.GetPolicyFiltersV2(ctx, &policy.GetPolicyFiltersV2Req{Mrn: assetMrn})
	require.NoError(t, err)
	dependsOn := map[string][]string{}
	for _, d := range resp.Dependencies {
		dependsOn[d.CodeId] = d.DependsOn
	}

	runtime := testutils.LinuxMock()
	all, errs := executor.ExecuteFilterQueries(ctx, runtime, resp.Filters, 5*time.Second)
	require.Empty(t, errs)
	applicable, errs := executor.ExecuteFilterQueriesWithDependencies(ctx, runtime,
		executor.AssetFilters{Filters: resp.Filters, DependsOn: dependsOn}, 5*time.Second)
	require.Empty(t, errs)

	want, wantErr := srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{AssetMrn: assetMrn, AssetFilters: all})
	got, gotErr := srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{AssetMrn: assetMrn, AssetFilters: applicable})
	require.NoError(t, wantErr)
	require.NoError(t, gotErr)

	assert.Len(t, want.ExecutionJob.Queries, wantQueries)
	assert.Equal(t, want.ExecutionJob.Checksum, got.ExecutionJob.Checksum)
	assert.ElementsMatch(t, reportedIDs(want), reportedIDs(got))
}

// reportedIDs returns what the reporting jobs of a resolved policy report on.
// The UUIDs of the jobs depend on the matched filters, so they are no use for
// a comparison.
func reportedIDs(rp *policy.ResolvedPolicy) []string {
	res := []string{}
	for _, job := range rp.CollectorJob.ReportingJobs {
		res = append(res, job.QrId)
	}
	return res
}

// In each bundle the windows group does not match the Linux asset, and the
// filter of its check is true. The resolver looks at a policy when one of its
// filters matched, so that filter alone can make a difference.
func TestPolicyFiltersV2_SameResolution(t *testing.T) {
	const windowsGroup = `
      - filters: asset.family.contains('windows')
        checks:
          - uid: windows-check
            filters: asset.platform != 'w'
            mql: 1 == 1
`
	// The asset has the tested policy and a policy for unix. The unix policy
	// matches, so the scan has a matched filter that is not one of the tested
	// policy.
	const withUnixPolicy = `
owner_mrn: //test.sth
policies:
  - uid: policy-one
    groups:
      - policies:
          - uid: tested
          - uid: unix-policy
  - uid: unix-policy
    groups:
      - filters: asset.family.contains('unix')
        checks:
          - uid: unix-check
            mql: 9 == 9
`

	t.Run("a check without filters in a group without filters", func(t *testing.T) {
		sameResolution(t, withUnixPolicy+`
  - uid: tested
    groups:`+windowsGroup+`
      - checks:
          - uid: always-check
            mql: 2 == 2
`, 2)
	})

	t.Run("a variant without filters in a group without filters", func(t *testing.T) {
		sameResolution(t, withUnixPolicy+`
  - uid: tested
    groups:`+windowsGroup+`
      - checks:
          - uid: check-with-variants
            variants:
              - uid: variant-macos
              - uid: variant-any
queries:
  - uid: variant-macos
    filters: asset.platform == 'macos'
    mql: 3 == 3
  - uid: variant-any
    mql: 4 == 4
`, 2)
	})

	t.Run("a policy without filters next to the policy with the windows group", func(t *testing.T) {
		sameResolution(t, withUnixPolicy+`
  - uid: tested
    groups:
      - policies:
          - uid: windows-policy
          - uid: always-policy
  - uid: windows-policy
    groups:`+windowsGroup+`
  - uid: always-policy
    groups:
      - checks:
          - uid: always-check
            mql: 2 == 2
`, 2)
	})

	t.Run("a group without filters whose check does not match", func(t *testing.T) {
		sameResolution(t, withUnixPolicy+`
  - uid: tested
    groups:`+windowsGroup+`
      - checks:
          - uid: macos-check
            filters: asset.platform == 'macos'
            mql: 2 == 2
`, 1)
	})

	t.Run("only the windows group", func(t *testing.T) {
		sameResolution(t, withUnixPolicy+`
  - uid: tested
    groups:`+windowsGroup, 1)
	})

	// Without the unix policy no unconditional filter matches. The resolver
	// refuses an asset for which no filter matched at all.
	t.Run("only the windows group, and no other policy", func(t *testing.T) {
		sameResolution(t, `
owner_mrn: //test.sth
policies:
  - uid: policy-one
    groups:`+windowsGroup, 0)
	})
}
