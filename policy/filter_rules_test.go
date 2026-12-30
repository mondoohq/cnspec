// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy_test

import (
	"context"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/executor"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
	"go.mondoo.com/ranger-rpc/codes"
	"go.mondoo.com/ranger-rpc/status"
)

// filterRulesScan scans a Linux asset that has the policy "policy-one" of the
// bundle.
type filterRulesScan struct {
	srv      *policy.LocalServices
	runtime  llx.Runtime
	assetMrn string
}

func newFilterRulesScan(t *testing.T, runtime llx.Runtime, bundle string) filterRulesScan {
	t.Helper()
	return newFilterRulesScanOfBundle(t, runtime, "owner_mrn: //test.sth\n"+bundle)
}

// newFilterRulesScanOfBundle takes a complete bundle with the owner
// //test.sth. The asset gets "policy-one", which can be a query pack, and
// every framework of the bundle.
func newFilterRulesScanOfBundle(t *testing.T, runtime llx.Runtime, bundle string) filterRulesScan {
	t.Helper()
	assetMrn := "//test.sth/assets/" + t.Name()
	parsed := parseBundle(t, bundle)
	// A query pack becomes a policy, as when a bundle is loaded from a file.
	parsed.Prepare()
	frameworks := []string{}
	for _, f := range parsed.Frameworks {
		frameworks = append(frameworks, frameworkMrn(f.Uid))
	}
	srv := initResolver(t,
		[]*testAsset{{asset: assetMrn, policies: []string{policyMrn("policy-one")}, frameworks: frameworks}},
		[]*policy.Bundle{parsed})
	return filterRulesScan{srv: srv, runtime: runtime, assetMrn: assetMrn}
}

// v2Rules returns a context in which the resolver uses the V2 filter rules.
func v2Rules(ctx context.Context) context.Context {
	return mql.WithFeature(ctx, mql.PolicyFiltersV2)
}

// v1 does what a scan does without the PolicyFiltersV2 feature: it runs every
// filter and resolves with the matched ones.
func (s filterRulesScan) v1(t *testing.T) (*policy.ResolvedPolicy, error) {
	t.Helper()
	ctx := context.Background()
	filters, err := s.srv.GetPolicyFilters(ctx, &policy.Mrn{Mrn: s.assetMrn})
	require.NoError(t, err)
	matched, errs := executor.ExecuteFilterQueries(ctx, s.runtime, filters.Items, 5*time.Second)
	require.Empty(t, errs)

	return s.srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{AssetMrn: s.assetMrn, AssetFilters: matched})
}

// v2 does what a scan does with the PolicyFiltersV2 feature: it runs the
// filters by their dependencies and resolves with the V2 filter rules.
func (s filterRulesScan) v2(t *testing.T) (*policy.ResolvedPolicy, error) {
	t.Helper()
	ctx := context.Background()
	resp, err := s.srv.GetPolicyFiltersV2(ctx, &policy.GetPolicyFiltersV2Req{Mrn: s.assetMrn})
	require.NoError(t, err)
	matched, errs := executor.ExecuteFilterQueriesWithDependencies(ctx, s.runtime, resp, 5*time.Second)
	require.Empty(t, errs)

	return s.srv.ResolveAndUpdateJobs(v2Rules(ctx), &policy.UpdateAssetJobsReq{AssetMrn: s.assetMrn, AssetFilters: matched})
}

// v2WithEveryFilter resolves with the V2 filter rules after it ran every
// filter. This is a scan that got no dependencies: the list is best effort.
func (s filterRulesScan) v2WithEveryFilter(t *testing.T) (*policy.ResolvedPolicy, error) {
	t.Helper()
	ctx := context.Background()
	resp, err := s.srv.GetPolicyFiltersV2(ctx, &policy.GetPolicyFiltersV2Req{Mrn: s.assetMrn})
	require.NoError(t, err)
	matched, errs := executor.ExecuteFilterQueries(ctx, s.runtime, resp.Filters, 5*time.Second)
	require.Empty(t, errs)

	return s.srv.ResolveAndUpdateJobs(v2Rules(ctx), &policy.UpdateAssetJobsReq{AssetMrn: s.assetMrn, AssetFilters: matched})
}

// resolvedQueries returns the UIDs of the checks, queries and variants that a
// resolved policy reports on.
func resolvedQueries(rp *policy.ResolvedPolicy) []string {
	const prefix = "//test.sth/queries/"
	res := []string{}
	for _, job := range rp.CollectorJob.ReportingJobs {
		if uid, ok := strings.CutPrefix(job.QrId, prefix); ok {
			res = append(res, uid)
		}
	}
	sort.Strings(res)
	return res
}

// requireNoPolicyForAsset checks that the resolver refused the asset with the
// error of an asset to which no policy applies.
func requireNoPolicyForAsset(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Contains(t, err.Error(), "asset doesn't support any policies")
}

// filterKind is what a group, check or variant of the matrix has as filters.
type filterKind string

const (
	noFilters     filterKind = "no filters"
	filterMatches filterKind = "a filter that matches"
	filterNoMatch filterKind = "a filter that does not match"
)

var filterKinds = []filterKind{noFilters, filterMatches, filterNoMatch}

// applies is the rule under test: "no filters" applies to every asset, and a
// filter applies when it matches.
func (k filterKind) applies() bool { return k != filterNoMatch }

// yaml returns the filters line. Each owner has an MQL text of its own, so no
// two filters of a bundle have the same code ID by accident.
func (k filterKind) yaml(indent, owner string) string {
	switch k {
	case filterMatches:
		return indent + "filters: asset.platform != '" + owner + "'\n"
	case filterNoMatch:
		return indent + "filters: asset.platform == '" + owner + "'\n"
	}
	return ""
}

// matrixPlacement puts the policy "tested" somewhere under "policy-one".
type matrixPlacement struct {
	name string
	// policies are the policies around "tested".
	policies string
	// alwaysResolved are the queries of those policies that apply to the asset.
	alwaysResolved []string
}

var matrixPlacements = []matrixPlacement{
	{
		name: "the only policy",
		policies: `
policies:
  - uid: policy-one
    groups:
      - policies:
          - uid: tested
`,
	},
	{
		name: "next to a policy that matches",
		policies: `
policies:
  - uid: policy-one
    groups:
      - policies:
          - uid: tested
          - uid: matching-policy
  - uid: matching-policy
    groups:
      - filters: asset.platform != 'matching-policy'
        checks:
          - uid: matching-policy-check
            mql: 7 == 7
`,
		alwaysResolved: []string{"matching-policy-check"},
	},
	{
		// The policies next to "tested" under its parent give the parent no
		// matched filter: one does not match, and one has a check filter that
		// is true in a group that does not match.
		name: "under a parent, next to policies that do not match",
		policies: `
policies:
  - uid: policy-one
    groups:
      - policies:
          - uid: parent
          - uid: matching-policy
  - uid: matching-policy
    groups:
      - filters: asset.platform != 'matching-policy'
        checks:
          - uid: matching-policy-check
            mql: 7 == 7
  - uid: parent
    groups:
      - policies:
          - uid: tested
          - uid: other-policy
  - uid: other-policy
    groups:
      - filters: asset.platform == 'other-policy-group'
        checks:
          - uid: other-policy-check
            filters: asset.platform != 'other-policy-check'
            mql: 8 == 8
`,
		alwaysResolved: []string{"matching-policy-check"},
	},
}

// requireResolvedQueries checks that the scan resolves to the wanted queries.
// When nothing applies to the asset, the scan runs nothing: the resolver
// refuses the asset when no filter matched, and gives it a policy without
// checks when one did (requireNothingRuns).
func requireResolvedQueries(t *testing.T, want []string, scan func(*testing.T) (*policy.ResolvedPolicy, error)) {
	t.Helper()
	rp, err := scan(t)
	if len(want) == 0 {
		requireNothingRuns(t, rp, err)
		return
	}
	require.NoError(t, err)
	assert.Equal(t, want, resolvedQueries(rp))
}

// requireNothingRuns checks that the asset is refused or has a policy without
// checks.
func requireNothingRuns(t *testing.T, rp *policy.ResolvedPolicy, err error) {
	t.Helper()
	if err != nil {
		requireNoPolicyForAsset(t, err)
		return
	}
	assert.Empty(t, resolvedQueries(rp))
	assert.Empty(t, rp.ExecutionJob.Queries)
}

// Every combination of a group and two checks in it, each with no filters, a
// filter that matches or a filter that does not match, for a policy in three
// places. A check runs when its group applies and the check applies. Nothing
// else has an effect: not the other check, and not the policies around it.
func TestFilterRulesV2_Matrix(t *testing.T) {
	runtime := testutils.LinuxMock()

	for _, placement := range matrixPlacements {
		for _, group := range filterKinds {
			for _, checkA := range filterKinds {
				for _, checkB := range filterKinds {
					name := placement.name + "/group with " + string(group) + "/check-a with " + string(checkA) + "/check-b with " + string(checkB)
					t.Run(name, func(t *testing.T) {
						bundle := placement.policies + `
  - uid: tested
    groups:
` + "      - title: the group\n" + group.yaml("        ", "group") + `        checks:
          - uid: check-a
` + checkA.yaml("            ", "check-a") + `            mql: 1 == 1
          - uid: check-b
` + checkB.yaml("            ", "check-b") + `            mql: 2 == 2
`
						want := append([]string{}, placement.alwaysResolved...)
						if group.applies() && checkA.applies() {
							want = append(want, "check-a")
						}
						if group.applies() && checkB.applies() {
							want = append(want, "check-b")
						}
						sort.Strings(want)

						scan := newFilterRulesScan(t, runtime, bundle)
						requireResolvedQueries(t, want, scan.v2)
						// The dependencies are best effort. A scan that ran every
						// filter must get the same result.
						requireResolvedQueries(t, want, scan.v2WithEveryFilter)
					})
				}
			}
		}
	}
}

// The same for a check with two variants. The check runs with the first
// variant that applies.
func TestFilterRulesV2_VariantMatrix(t *testing.T) {
	runtime := testutils.LinuxMock()

	for _, placement := range matrixPlacements {
		for _, group := range filterKinds {
			for _, first := range filterKinds {
				for _, second := range filterKinds {
					name := placement.name + "/group with " + string(group) + "/first variant with " + string(first) + "/second variant with " + string(second)
					t.Run(name, func(t *testing.T) {
						bundle := placement.policies + `
  - uid: tested
    groups:
` + "      - title: the group\n" + group.yaml("        ", "group") + `        checks:
          - uid: check-with-variants
queries:
  - uid: check-with-variants
    variants:
      - uid: first-variant
      - uid: second-variant
  - uid: first-variant
` + first.yaml("    ", "first-variant") + `    mql: 1 == 1
  - uid: second-variant
` + second.yaml("    ", "second-variant") + `    mql: 2 == 2
`
						want := append([]string{}, placement.alwaysResolved...)
						switch {
						case !group.applies():
						case first.applies():
							want = append(want, "check-with-variants", "first-variant")
						case second.applies():
							want = append(want, "check-with-variants", "second-variant")
						}
						sort.Strings(want)

						scan := newFilterRulesScan(t, runtime, bundle)
						requireResolvedQueries(t, want, scan.v2)
						requireResolvedQueries(t, want, scan.v2WithEveryFilter)
					})
				}
			}
		}
	}
}

// The policies around these tests: "tested" is under a parent, next to a
// windows policy. The windows group does not match the Linux asset, and the
// filter of its check is WINDOWS_CHECK_FILTER. A unix policy next to the
// parent matches the asset.
const filterRulesParent = `
policies:
  - uid: policy-one
    groups:
      - policies:
          - uid: parent
          - uid: unix-policy
  - uid: unix-policy
    groups:
      - filters: asset.family.contains('unix')
        checks:
          - uid: unix-check
            mql: 9 == 9
  - uid: parent
    groups:
      - policies:
          - uid: tested
          - uid: windows-policy
  - uid: windows-policy
    groups:
      - filters: asset.family.contains('windows')
        checks:
          - uid: windows-check
            filters: WINDOWS_CHECK_FILTER
            mql: 1 == 1
`

func filterRulesParentWith(windowsCheckFilter, tested string) string {
	return strings.Replace(filterRulesParent, "WINDOWS_CHECK_FILTER", windowsCheckFilter, 1) + tested
}

const (
	testedWithoutFilters = `
  - uid: tested
    groups:
      - checks:
          - uid: always-check
            mql: 2 == 2
`
	testedWithRiskFactor = `
  - uid: tested
    risk_factors:
      - uid: always-risk
        title: A risk factor without filters
        indicator: asset-in-use
        magnitude: 0.5
        checks:
          - uid: always-risk-check
            mql: 3 == 3
`
	testedWithFilters = `
  - uid: tested
    groups:
      - filters: asset.family.contains('unix')
        checks:
          - uid: filtered-check
            filters: asset.platform != 'f'
            mql: 2 == 2
      - checks:
          - uid: macos-check
            filters: asset.platform == 'macos'
            mql: 4 == 4
`
)

// With the V1 rules, content without filters runs only when a filter of other
// content under the same parent matched: here, the filter of a windows check.
// With the V2 rules it runs on every asset.
func TestFilterRulesV2_ContentWithoutFilters(t *testing.T) {
	runtime := testutils.LinuxMock()
	const windowsCheckApplies, windowsCheckDoesNotApply = "asset.platform != 'w'", "asset.platform == 'w'"

	t.Run("a check without filters, V1", func(t *testing.T) {
		rp, err := newFilterRulesScan(t, runtime, filterRulesParentWith(windowsCheckApplies, testedWithoutFilters)).v1(t)
		require.NoError(t, err)
		assert.Equal(t, []string{"always-check", "unix-check"}, resolvedQueries(rp))

		rp, err = newFilterRulesScan(t, runtime, filterRulesParentWith(windowsCheckDoesNotApply, testedWithoutFilters)).v1(t)
		require.NoError(t, err)
		assert.Equal(t, []string{"unix-check"}, resolvedQueries(rp))
	})

	t.Run("a check without filters, V2", func(t *testing.T) {
		for _, windowsCheckFilter := range []string{windowsCheckApplies, windowsCheckDoesNotApply} {
			rp, err := newFilterRulesScan(t, runtime, filterRulesParentWith(windowsCheckFilter, testedWithoutFilters)).v2(t)
			require.NoError(t, err)
			assert.Equal(t, []string{"always-check", "unix-check"}, resolvedQueries(rp))
		}
	})

	t.Run("a risk factor without filters", func(t *testing.T) {
		scan := newFilterRulesScan(t, runtime, filterRulesParentWith(windowsCheckDoesNotApply, testedWithRiskFactor))
		rp, err := scan.v1(t)
		require.NoError(t, err)
		assert.Empty(t, rp.CollectorJob.RiskFactors)

		rp, err = scan.v2(t)
		require.NoError(t, err)
		assert.Contains(t, rp.CollectorJob.RiskFactors, "//test.sth/risks/always-risk")
	})

	// Both scans send the same matched filters. Each must get the policy of
	// its own rules, also from the cache.
	t.Run("the cache keeps the two rules apart", func(t *testing.T) {
		scan := newFilterRulesScan(t, runtime, filterRulesParentWith(windowsCheckDoesNotApply, testedWithoutFilters))
		for range 2 {
			rp, err := scan.v1(t)
			require.NoError(t, err)
			assert.Equal(t, []string{"unix-check"}, resolvedQueries(rp))

			rp, err = scan.v2(t)
			require.NoError(t, err)
			assert.Equal(t, []string{"always-check", "unix-check"}, resolvedQueries(rp))
		}
	})

	t.Run("an asset with only content without filters", func(t *testing.T) {
		scan := newFilterRulesScan(t, runtime, `
policies:
  - uid: policy-one
    groups:
      - checks:
          - uid: always-check
            mql: 2 == 2
`)
		_, err := scan.v1(t)
		requireNoPolicyForAsset(t, err)

		rp, err := scan.v2(t)
		require.NoError(t, err)
		assert.Equal(t, []string{"always-check"}, resolvedQueries(rp))
	})

	// The windows group does not match, so the filter of its check has no
	// effect. With the V1 rules it is enough to resolve a policy without
	// checks. With the V2 rules nothing applies to the asset.
	t.Run("an asset with only a check filter of a group that does not match", func(t *testing.T) {
		scan := newFilterRulesScan(t, runtime, `
policies:
  - uid: policy-one
    groups:
      - filters: asset.family.contains('windows')
        checks:
          - uid: windows-check
            filters: asset.platform != 'w'
            mql: 1 == 1
`)
		rp, err := scan.v1(t)
		require.NoError(t, err)
		assert.Empty(t, resolvedQueries(rp))

		// A scan that skipped the filter has no matched filter: refused.
		_, err = scan.v2(t)
		requireNoPolicyForAsset(t, err)
		// A scan that ran it has a matched filter: a policy without checks,
		// as with the V1 rules.
		rp, err = scan.v2WithEveryFilter(t)
		require.NoError(t, err)
		assert.Empty(t, rp.ExecutionJob.Queries)
	})

	// Content that the resolver does not add is not content for every asset:
	// an expired group, a policy that is deactivated, and a child policy in a
	// group that does not match.
	for name, bundle := range map[string]string{
		"an expired group": `
policies:
  - uid: policy-one
    groups:
      - end_date: 1000
        checks:
          - uid: always-check
            mql: 2 == 2
`,
		"a deactivated policy": `
policies:
  - uid: policy-one
    groups:
      - policies:
          - uid: tested
            action: 2
  - uid: tested
    groups:
      - checks:
          - uid: always-check
            mql: 2 == 2
`,
		"a policy in a group that does not match": `
policies:
  - uid: policy-one
    groups:
      - filters: asset.family.contains('windows')
        policies:
          - uid: tested
  - uid: tested
    groups:
      - checks:
          - uid: always-check
            mql: 2 == 2
`,
	} {
		t.Run(name+" is not content for every asset", func(t *testing.T) {
			scan := newFilterRulesScan(t, runtime, bundle)
			_, err := scan.v1(t)
			requireNoPolicyForAsset(t, err)
			_, err = scan.v2(t)
			requireNoPolicyForAsset(t, err)
		})
	}

	t.Run("a data query without filters", func(t *testing.T) {
		rp, err := newFilterRulesScan(t, runtime, filterRulesParentWith(windowsCheckDoesNotApply, `
  - uid: tested
    groups:
      - queries:
          - uid: always-query
            mql: asset.name
`)).v2(t)
		require.NoError(t, err)
		assert.Equal(t, []string{"always-query", "unix-check"}, resolvedQueries(rp))
	})

	// UpdateAssetJobs and Resolve follow the same rules as
	// ResolveAndUpdateJobs.
	t.Run("the other resolve calls have the V2 rules too", func(t *testing.T) {
		scan := newFilterRulesScan(t, runtime, `
policies:
  - uid: policy-one
    groups:
      - checks:
          - uid: always-check
            mql: 2 == 2
`)
		ctx := context.Background()
		_, err := scan.srv.UpdateAssetJobs(ctx, &policy.UpdateAssetJobsReq{AssetMrn: scan.assetMrn})
		requireNoPolicyForAsset(t, err)
		_, err = scan.srv.UpdateAssetJobs(v2Rules(ctx), &policy.UpdateAssetJobsReq{AssetMrn: scan.assetMrn})
		require.NoError(t, err)

		_, err = scan.srv.Resolve(ctx, &policy.ResolveReq{PolicyMrn: scan.assetMrn})
		requireNoPolicyForAsset(t, err)
		rp, err := scan.srv.Resolve(v2Rules(ctx), &policy.ResolveReq{PolicyMrn: scan.assetMrn})
		require.NoError(t, err)
		assert.Equal(t, []string{"always-check"}, resolvedQueries(rp))
	})
}

// When every check of a policy needs a filter, a scan with the V2 rules
// resolves to the same policy as a scan with the V1 rules, with fewer filters
// evaluated.
func TestFilterRulesV2_SameAsV1WhenEveryCheckNeedsAFilter(t *testing.T) {
	runtime := testutils.LinuxMock()

	for _, windowsCheckFilter := range []string{"asset.platform != 'w'", "asset.platform == 'w'"} {
		t.Run("windows check filter "+windowsCheckFilter, func(t *testing.T) {
			scan := newFilterRulesScan(t, runtime, filterRulesParentWith(windowsCheckFilter, testedWithFilters))
			want, err := scan.v1(t)
			require.NoError(t, err)
			got, err := scan.v2(t)
			require.NoError(t, err)

			assert.Equal(t, []string{"filtered-check", "unix-check"}, resolvedQueries(want))
			assert.Equal(t, want.ExecutionJob.Checksum, got.ExecutionJob.Checksum)
			assert.Equal(t, resolvedQueries(want), resolvedQueries(got))
		})
	}
}

// reportingJobIDs returns what every reporting job of a resolved policy
// reports on: policies, checks, queries and variants.
func reportingJobIDs(rp *policy.ResolvedPolicy) []string {
	res := []string{}
	for _, job := range rp.CollectorJob.ReportingJobs {
		res = append(res, job.QrId)
	}
	sort.Strings(res)
	return res
}

// A policy of a space always has a reporting job when the resolver looks at
// it, also when none of its checks apply. So these bundles show which
// policies the resolver looks at.
const spaceMrnPrefix = "//captain.api.mondoo.app/spaces/acme"

func newSpaceScan(t *testing.T, runtime llx.Runtime, bundle string) filterRulesScan {
	t.Helper()
	assetMrn := "//test.sth/assets/" + t.Name()
	srv := initResolver(t,
		[]*testAsset{{asset: assetMrn, policies: []string{spaceMrnPrefix + "/policies/policy-one"}}},
		[]*policy.Bundle{parseBundle(t, "owner_mrn: "+spaceMrnPrefix+"\n"+bundle)})
	return filterRulesScan{srv: srv, runtime: runtime, assetMrn: assetMrn}
}

// With the V2 rules the resolver looks at a policy only when something in it
// applies. A filter without an effect does not make a policy apply, so a scan
// that skipped such a filter and a scan that ran it get the same policy.
func TestFilterRulesV2_PoliciesTheResolverLooksAt(t *testing.T) {
	runtime := testutils.LinuxMock()
	scan := newSpaceScan(t, runtime, `
policies:
  - uid: policy-one
    groups:
      - policies:
          - uid: custom-unix
          - uid: custom-windows
          - uid: custom-expired
          - uid: custom-no-check
  - uid: custom-unix
    groups:
      - filters: asset.family.contains('unix')
        checks:
          - uid: unix-check
            mql: 1 == 1
  # The group does not match. The filter of its check is true.
  - uid: custom-windows
    groups:
      - filters: asset.family.contains('windows')
        checks:
          - uid: windows-check
            filters: asset.platform != 'w'
            mql: 2 == 2
  - uid: custom-expired
    groups:
      - end_date: 1000
        checks:
          - uid: expired-check
            mql: 3 == 3
  # The group matches. Its check does not.
  - uid: custom-no-check
    groups:
      - filters: asset.platform != 'n'
        checks:
          - uid: macos-check
            filters: asset.platform == 'macos'
            mql: 4 == 4
`)
	want := []string{
		spaceMrnPrefix + "/policies/custom-unix",
		spaceMrnPrefix + "/queries/unix-check",
		"root",
	}

	skipped, err := scan.v2(t)
	require.NoError(t, err)
	everyFilter, err := scan.v2WithEveryFilter(t)
	require.NoError(t, err)

	assert.Subset(t, reportingJobIDs(skipped), want)
	assert.Equal(t, reportingJobIDs(skipped), reportingJobIDs(everyFilter))
	for _, id := range reportingJobIDs(everyFilter) {
		assert.NotContains(t, id, "custom-windows")
		assert.NotContains(t, id, "custom-expired")
		assert.NotContains(t, id, "custom-no-check")
	}

	// With the V1 rules the true filter of the windows check is enough.
	v1, err := scan.v1(t)
	require.NoError(t, err)
	assert.Contains(t, reportingJobIDs(v1), spaceMrnPrefix+"/policies/custom-windows")
}

// refused is the result of a scan for which the resolver refused the asset.
var refused = []string{"refused: asset doesn't support any policies"}

// policyWithoutChecks is the result of a scan to which nothing applies, for
// an asset with a matched filter.
var policyWithoutChecks = []string{}

// scanResult returns what a scan resolved to: the UIDs of the checks, queries
// and variants, "risk:<uid>" for each risk factor and "control:<uid>" for each
// control of a framework. It returns refused when the resolver refused the
// asset.
func scanResult(t *testing.T, rp *policy.ResolvedPolicy, err error) []string {
	t.Helper()
	if err != nil {
		requireNoPolicyForAsset(t, err)
		return refused
	}
	res := resolvedQueries(rp)
	for mrn := range rp.CollectorJob.RiskFactors {
		res = append(res, "risk:"+strings.TrimPrefix(mrn, "//test.sth/risks/"))
	}
	for _, job := range rp.CollectorJob.ReportingJobs {
		if uid, ok := strings.CutPrefix(job.QrId, "//test.sth/controls/"); ok {
			res = append(res, "control:"+uid)
		}
	}
	sort.Strings(res)
	return res
}

// Each file in testdata/filter-rules is one policy shape, with a comment
// that says what it shows. The asset has "policy-one".
//
// The names in the files say the result: a check "runs..." with both sets of
// rules, "runs-with-v2-only" is what the V2 rules fix, and "does-not-run..."
// with neither. A check that does not run is in no list below.
//
// v1 is what a scan resolves to today. v2 is what a scan with the
// PolicyFiltersV2 feature resolves to: it must be the same when the scan
// skipped filters and when it ran every filter.
func TestFilterRulesV2_Testdata(t *testing.T) {
	runtime := testutils.LinuxMock()

	tests := []struct {
		file string
		v1   []string
		v2   []string
	}{
		{"01-policy-without-filters", refused, []string{"runs-with-v2-only"}},
		{"02-group-without-filters", []string{"runs-check-filter-matches", "runs-check-without-filters"}, []string{"runs-check-filter-matches", "runs-check-without-filters"}},
		{"03-group-with-filter-that-matches", []string{"runs-check-filter-matches", "runs-check-without-filters"}, []string{"runs-check-filter-matches", "runs-check-without-filters"}},
		{"04-group-with-filter-that-does-not-match", policyWithoutChecks, refused},
		{"05-two-groups-other-filter-true", []string{"runs-check-without-filters"}, []string{"runs-check-without-filters"}},
		{"06-two-groups-other-filter-false", refused, []string{"runs-with-v2-only"}},
		{"07-policy-without-filters-other-filter-true", []string{"runs-check-without-filters"}, []string{"runs-check-without-filters"}},
		{"08-policy-without-filters-other-filter-false", refused, []string{"runs-with-v2-only"}},
		{"09-policy-without-filters-next-to-matching-policy-other-filter-true", []string{"runs-check-of-policy-that-matches", "runs-check-without-filters"}, []string{"runs-check-of-policy-that-matches", "runs-check-without-filters"}},
		{"10-policy-without-filters-next-to-matching-policy-other-filter-false", []string{"runs-check-of-policy-that-matches"}, []string{"runs-check-of-policy-that-matches", "runs-with-v2-only"}},
		{"11-variant-without-filters", refused, []string{"runs-with-v2-only", "variant-used-without-filters"}},
		{"12-variants-first-one-that-applies", []string{"runs-check-with-variants", "variant-used-filter-matches"}, []string{"runs-check-with-variants", "variant-used-filter-matches"}},
		{"13-data-query-without-filters", refused, []string{"runs-with-v2-only"}},
		{"14-risk-factor-without-filters", refused, []string{"risk:risk-factor-with-v2-only"}},
		{"15-expired-group", refused, refused},
		{"16-deactivated-policy", refused, refused},
		{"17-policy-under-group-with-filter-that-does-not-match", refused, refused},
		{"18-policy-under-group-with-filter-that-matches", []string{"runs-check-without-filters"}, []string{"runs-check-without-filters"}},
		{"19-variants-check-with-filters-of-its-own", refused, []string{"runs-with-v2-only", "variant-used-without-filters"}},
		{"20-variant-of-two-checks", []string{"runs-check-in-group-that-matches", "variant-used-by-the-check-that-runs"}, []string{"runs-check-in-group-that-matches", "variant-used-by-the-check-that-runs"}},
		{"21-variant-that-is-also-a-check", []string{"runs-as-a-check-of-its-own"}, []string{"runs-as-a-check-of-its-own"}},
		{"22-variants-in-a-data-query", refused, []string{"runs-with-v2-only", "variant-used-without-filters"}},
		{"23-variants-check-deactivated-by-another-policy", refused, []string{"reported-as-disabled-with-v2-only"}},
		{"24-check-without-filters-deactivated-by-another-policy", refused, []string{"reported-as-disabled-with-v2-only"}},
		{"25-policy-with-two-parents", []string{"runs-check-without-filters"}, []string{"runs-check-without-filters"}},
		{"26-risk-factor-with-filter-that-matches", []string{"risk:risk-factor"}, []string{"risk:risk-factor"}},
		{"27-risk-factor-with-filter-that-does-not-match", refused, refused},
		{"28-query-pack-variant-without-filters", refused, []string{"runs-with-v2-only", "variant-used-without-filters"}},
		{"29-framework-control-for-check-without-filters", refused, []string{"control:control-reported-with-v2-only", "runs-with-v2-only"}},
		{"30-framework-control-for-check-with-filter-that-matches", []string{"control:control-reported", "runs-check-filter-matches"}, []string{"control:control-reported", "runs-check-filter-matches"}},
		{"31-group-filter-that-is-also-a-check-filter", []string{"runs-check-in-group-with-shared-filter"}, []string{"runs-check-in-group-with-shared-filter"}},
		{"32-framework-control-for-check-in-group-that-does-not-match", policyWithoutChecks, refused},
	}

	files, err := os.ReadDir("testdata/filter-rules")
	require.NoError(t, err)
	require.Len(t, files, len(tests), "every file in testdata/filter-rules has a row here")

	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			bundle, err := os.ReadFile("testdata/filter-rules/" + tt.file + ".mql.yaml")
			require.NoError(t, err)
			scan := newFilterRulesScanOfBundle(t, runtime, string(bundle))

			rp, err := scan.v1(t)
			assert.Equal(t, tt.v1, scanResult(t, rp, err), "V1 rules")

			rp, err = scan.v2(t)
			assert.Equal(t, tt.v2, scanResult(t, rp, err), "V2 rules, skipped filters")

			rp, err = scan.v2WithEveryFilter(t)
			if tt.file == "04-group-with-filter-that-does-not-match" || tt.file == "32-framework-control-for-check-in-group-that-does-not-match" {
				// The filter of the check is true and has no effect. A scan
				// that ran it has a matched filter, so the asset gets a
				// policy without checks, as with the V1 rules.
				assert.Equal(t, policyWithoutChecks, scanResult(t, rp, err), "V2 rules, every filter")
				return
			}
			assert.Equal(t, tt.v2, scanResult(t, rp, err), "V2 rules, every filter")
		})
	}
}

// A check that another policy deactivates is in the resolved policy as a
// disabled check: the only query to execute is the placeholder of the
// resolver, with and without variants.
func TestFilterRulesV2_DeactivatedCheck(t *testing.T) {
	runtime := testutils.LinuxMock()
	for _, file := range []string{
		"23-variants-check-deactivated-by-another-policy",
		"24-check-without-filters-deactivated-by-another-policy",
	} {
		t.Run(file, func(t *testing.T) {
			bundle, err := os.ReadFile("testdata/filter-rules/" + file + ".mql.yaml")
			require.NoError(t, err)
			rp, err := newFilterRulesScanOfBundle(t, runtime, string(bundle)).v2(t)
			require.NoError(t, err)

			mql := executedMql(rp)
			require.Len(t, mql, 1)
			assert.Contains(t, mql[0], "// Disabled")
		})
	}
}

// exceptionFor returns the exceptions of a config file for the asset of the
// scan: one group of the given type for the check.
func exceptionFor(scan filterRulesScan, groupType policy.GroupType, checkUID string) map[string][]*policy.PolicyGroup {
	return map[string][]*policy.PolicyGroup{
		scan.assetMrn: {{Type: groupType, Checks: []*policy.Mquery{{Mrn: queryMrn(checkUID)}}}},
	}
}

// An exception for a check without filters has the same effect with the V1
// and the V2 rules. The asset has a policy that matches, and a parent policy
// with the check without filters.
func TestFilterRulesV2_Exceptions(t *testing.T) {
	runtime := testutils.LinuxMock()
	// In this file the V1 rules reach the check without filters too.
	bothRules, err := os.ReadFile("testdata/filter-rules/09-policy-without-filters-next-to-matching-policy-other-filter-true.mql.yaml")
	require.NoError(t, err)
	// In this file only the V2 rules reach it.
	v2Only, err := os.ReadFile("testdata/filter-rules/10-policy-without-filters-next-to-matching-policy-other-filter-false.mql.yaml")
	require.NoError(t, err)

	for name, groupType := range map[string]policy.GroupType{"disabled": policy.GroupType_DISABLE, "ignored": policy.GroupType_IGNORED} {
		t.Run("a check without filters that is "+name, func(t *testing.T) {
			// Where both rules reach the check, they must agree on the whole
			// resolved policy.
			scan := newFilterRulesScanOfBundle(t, runtime, string(bothRules))
			scan.srv.AssetExceptions = exceptionFor(scan, groupType, "runs-check-without-filters")
			v1, err := scan.v1(t)
			require.NoError(t, err)
			v2, err := scan.v2(t)
			require.NoError(t, err)
			assert.Equal(t, v1.ExecutionJob.Checksum, v2.ExecutionJob.Checksum)
			assert.Equal(t, reportingJobIDs(v1), reportingJobIDs(v2))

			// The exception has an effect: the result is not the one of a
			// scan without exceptions.
			plain, err := newFilterRulesScanOfBundle(t, runtime, string(bothRules)).v2(t)
			require.NoError(t, err)
			if groupType == policy.GroupType_DISABLE {
				assert.NotEqual(t, plain.ExecutionJob.Checksum, v2.ExecutionJob.Checksum)
			}
			assert.NotEqual(t, plain.CollectorJob.Checksum, v2.CollectorJob.Checksum)

			// Where only the V2 rules reach the check, the exception applies
			// to it in the same way: the same queries are executed.
			v2OnlyScan := newFilterRulesScanOfBundle(t, runtime, string(v2Only))
			v2OnlyScan.srv.AssetExceptions = exceptionFor(v2OnlyScan, groupType, "runs-with-v2-only")
			v2OnlyResult, err := v2OnlyScan.v2(t)
			require.NoError(t, err)
			assert.Equal(t, v2.ExecutionJob.Checksum, v2OnlyResult.ExecutionJob.Checksum)
			assert.Len(t, resolvedQueries(v2OnlyResult), len(resolvedQueries(v2)))
		})
	}
}

// With the V2 rules the resolver looks at every policy. A property of a
// policy that does not apply to the asset must not change a check of a
// policy that applies.
func TestFilterRulesV2_PropertiesOfAPolicyThatDoesNotApply(t *testing.T) {
	runtime := testutils.LinuxMock()
	// Both policies have the check. The policy that does not apply sets the
	// property "limit" of the check to 99, and the resolver looks at it first.
	scan := newFilterRulesScan(t, runtime, `
policies:
  - uid: policy-one
    groups:
      - policies:
          - uid: a-policy-that-does-not-apply
          - uid: policy-that-applies
  - uid: a-policy-that-does-not-apply
    props:
      - uid: limit-of-the-policy-that-does-not-apply
        for:
          - uid: limit
        mql: return 99
    groups:
      - filters: asset.platform == "group-filter-does-not-match"
        checks:
          - uid: shared-check
  - uid: policy-that-applies
    groups:
      - filters: asset.platform != "group-filter-matches"
        checks:
          - uid: shared-check
queries:
  - uid: shared-check
    mql: props.limit == 1
    props:
      - uid: limit
        mql: return 1
`)
	v1, err := scan.v1(t)
	require.NoError(t, err)
	v2, err := scan.v2(t)
	require.NoError(t, err)

	assert.Equal(t, v1.ExecutionJob.Checksum, v2.ExecutionJob.Checksum)
	assert.Equal(t, executedMql(v1), executedMql(v2))
	assert.Contains(t, executedMql(v2), "return 1")
	assert.NotContains(t, executedMql(v2), "return 99")
}

// A policy that has only overrides connects no check to itself. Its
// properties still apply to the check it overrides, as with the V1 rules.
func TestFilterRulesV2_PropertiesOfAPolicyWithOverridesOnly(t *testing.T) {
	runtime := testutils.LinuxMock()
	scan := newFilterRulesScan(t, runtime, `
policies:
  - uid: policy-one
    groups:
      - policies:
          - uid: policy-with-overrides-only
          - uid: policy-with-the-check
  - uid: policy-with-overrides-only
    props:
      - uid: limit-of-the-overrides
        for:
          - uid: limit
        mql: return 99
    groups:
      - type: override
        filters: asset.platform != "group-filter-matches"
        checks:
          - uid: shared-check
            action: modify
            impact: 20
  - uid: policy-with-the-check
    groups:
      - filters: asset.platform != "group-filter-matches-too"
        checks:
          - uid: shared-check
queries:
  - uid: shared-check
    mql: props.limit == 1
    props:
      - uid: limit
        mql: return 1
`)
	v1, err := scan.v1(t)
	require.NoError(t, err)
	v2, err := scan.v2(t)
	require.NoError(t, err)

	assert.Equal(t, []string{"props.limit == 1", "return 99"}, executedMql(v1))
	assert.Equal(t, []string{"props.limit == 1", "return 99"}, executedMql(v2))
	assert.Equal(t, v1.ExecutionJob.Checksum, v2.ExecutionJob.Checksum)
	assert.Equal(t, v1.CollectorJob.Checksum, v2.CollectorJob.Checksum)
}

// executedMql returns the MQL of every query in the execution job.
func executedMql(rp *policy.ResolvedPolicy) []string {
	res := []string{}
	for _, q := range rp.ExecutionJob.Queries {
		res = append(res, q.Query)
	}
	sort.Strings(res)
	return res
}

// An exception for a check with variants, or for the variant that is used,
// has the same effect with the V1 and the V2 rules.
func TestFilterRulesV2_ExceptionsForVariants(t *testing.T) {
	runtime := testutils.LinuxMock()
	// Both sets of rules run this check, with its second variant.
	bundle, err := os.ReadFile("testdata/filter-rules/12-variants-first-one-that-applies.mql.yaml")
	require.NoError(t, err)
	plain, err := newFilterRulesScanOfBundle(t, runtime, string(bundle)).v2(t)
	require.NoError(t, err)

	for _, checkUID := range []string{"runs-check-with-variants", "variant-used-filter-matches"} {
		t.Run(checkUID+" is disabled", func(t *testing.T) {
			scan := newFilterRulesScanOfBundle(t, runtime, string(bundle))
			scan.srv.AssetExceptions = exceptionFor(scan, policy.GroupType_DISABLE, checkUID)
			v1, err := scan.v1(t)
			require.NoError(t, err)
			v2, err := scan.v2(t)
			require.NoError(t, err)

			assert.Equal(t, v1.ExecutionJob.Checksum, v2.ExecutionJob.Checksum)
			assert.Equal(t, reportingJobIDs(v1), reportingJobIDs(v2))
			// Nothing of the check is executed.
			mql := executedMql(v2)
			require.Len(t, mql, 1)
			assert.Contains(t, mql[0], "// Disabled")
		})

		t.Run(checkUID+" is ignored", func(t *testing.T) {
			scan := newFilterRulesScanOfBundle(t, runtime, string(bundle))
			scan.srv.AssetExceptions = exceptionFor(scan, policy.GroupType_IGNORED, checkUID)
			v1, err := scan.v1(t)
			require.NoError(t, err)
			v2, err := scan.v2(t)
			require.NoError(t, err)

			assert.Equal(t, v1.ExecutionJob.Checksum, v2.ExecutionJob.Checksum)
			assert.Equal(t, v1.CollectorJob.Checksum, v2.CollectorJob.Checksum)
			assert.Equal(t, reportingJobIDs(v1), reportingJobIDs(v2))
			// The check still runs, and its score is not counted.
			assert.Equal(t, executedMql(plain), executedMql(v2))
			assert.NotEqual(t, plain.CollectorJob.Checksum, v2.CollectorJob.Checksum)
		})
	}
}
