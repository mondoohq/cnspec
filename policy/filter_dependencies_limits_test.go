// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy_test

import (
	"context"
	"sort"
	"strings"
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

// resolveBothWays scans a Linux asset that has the policy "policy-one" of the
// bundle twice: once it runs every filter, as a scan without the
// PolicyFiltersV2 feature does, and once it skips filters by their
// dependencies. It resolves each set of matched filters.
func resolveBothWays(t *testing.T, bundle string) (everyFilter, skipped *policy.ResolvedPolicy, skippedErr error) {
	t.Helper()
	ctx := context.Background()
	assetMrn := "//test.sth/assets/" + t.Name()
	srv := initResolver(t,
		[]*testAsset{{asset: assetMrn, policies: []string{policyMrn("policy-one")}}},
		[]*policy.Bundle{parseBundle(t, "owner_mrn: //test.sth\n"+bundle)})

	resp, err := srv.GetPolicyFiltersV2(ctx, &policy.GetPolicyFiltersV2Req{Mrn: assetMrn})
	require.NoError(t, err)
	runtime := testutils.LinuxMock()
	all, errs := executor.ExecuteFilterQueries(ctx, runtime, resp.Filters, 5*time.Second)
	require.Empty(t, errs)
	applicable, errs := executor.ExecuteFilterQueriesWithDependencies(ctx, runtime, resp, 5*time.Second)
	require.Empty(t, errs)

	everyFilter, err = srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{AssetMrn: assetMrn, AssetFilters: all})
	require.NoError(t, err)
	skipped, skippedErr = srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{AssetMrn: assetMrn, AssetFilters: applicable})
	return everyFilter, skipped, skippedErr
}

// resolvedChecks returns the UIDs of the checks and queries that a resolved
// policy reports on.
func resolvedChecks(rp *policy.ResolvedPolicy) []string {
	res := []string{}
	for _, job := range rp.CollectorJob.ReportingJobs {
		if uid, ok := strings.CutPrefix(job.QrId, "//test.sth/queries/"); ok {
			res = append(res, uid)
		}
	}
	sort.Strings(res)
	return res
}

// The windows group does not match the Linux asset, and the filter of its
// check is true. A scan with dependencies skips that filter.
const windowsPolicy = `
  - uid: windows-policy
    groups:
      - filters: asset.family.contains('windows')
        checks:
          - uid: windows-check
            filters: asset.platform != 'w'
            mql: 1 == 1
`

const unixPolicy = `
  - uid: unix-policy
    groups:
      - filters: asset.family.contains('unix')
        checks:
          - uid: unix-check
            filters: asset.platform != 'u'
            mql: 9 == 9
`

// When every check of a policy has a filter or is in a group with filters, a
// scan that skips filters resolves to the same checks.
func TestAssetFilterDependencies_SameChecks(t *testing.T) {
	everyFilter, skipped, err := resolveBothWays(t, `
policies:
  - uid: policy-one
    groups:
      - policies:
          - uid: unix-policy
          - uid: windows-policy
          - uid: macos-policy
`+unixPolicy+windowsPolicy+`
  - uid: macos-policy
    groups:
      - checks:
          - uid: macos-check
            filters: asset.platform == 'macos'
            mql: 4 == 4
`)
	require.NoError(t, err)
	assert.Equal(t, []string{"unix-check"}, resolvedChecks(everyFilter))
	assert.Equal(t, everyFilter.ExecutionJob.Checksum, skipped.ExecutionJob.Checksum)
	assert.Equal(t, resolvedChecks(everyFilter), resolvedChecks(skipped))
}

// The resolver is not changed, and it uses a matched filter for more than the
// group. These are the cases in which a scan that skips filters gets another
// result (see filter_dependencies.go). They are known and accepted.
func TestAssetFilterDependencies_KnownLimits(t *testing.T) {
	// The resolver looks at "parent" only when one of its computed filters
	// matched. Those are the two filters of the windows policy.
	t.Run("a check without filters is lost when only a skipped filter matched under its parent", func(t *testing.T) {
		everyFilter, skipped, err := resolveBothWays(t, `
policies:
  - uid: policy-one
    groups:
      - policies:
          - uid: parent
          - uid: unix-policy
  - uid: parent
    groups:
      - policies:
          - uid: windows-policy
          - uid: always-policy
  - uid: always-policy
    groups:
      - checks:
          - uid: always-check
            mql: 2 == 2
`+unixPolicy+windowsPolicy)
		require.NoError(t, err)
		assert.Equal(t, []string{"always-check", "unix-check"}, resolvedChecks(everyFilter))
		assert.Equal(t, []string{"unix-check"}, resolvedChecks(skipped))
	})

	t.Run("an asset on which only a skipped filter is true is refused", func(t *testing.T) {
		everyFilter, _, err := resolveBothWays(t, `
policies:
  - uid: policy-one
    groups:
      - policies:
          - uid: windows-policy
`+windowsPolicy)
		assert.Empty(t, resolvedChecks(everyFilter))
		require.Error(t, err)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
		assert.Contains(t, err.Error(), "asset doesn't support any policies")
	})
}
