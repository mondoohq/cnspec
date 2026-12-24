// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy_test

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/datalakes/inmemory"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/executor"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
	"go.mondoo.com/mql/types"
)

func collectQueriesFromRiskFactors(p *policy.Policy, query map[string]*policy.Mquery) {
	for _, rf := range p.RiskFactors {
		for _, c := range rf.Checks {
			query[c.Mrn] = c
		}
		for _, q := range rf.Queries {
			query[q.Mrn] = q
		}
	}
}

func newResolvedPolicyTester(bundle *policy.Bundle, conf mqlc.CompilerConfig) *resolvedPolicyTester {
	m := bundle.ToMap()
	for _, p := range m.Policies {
		collectQueriesFromRiskFactors(p, m.Queries)
	}

	return &resolvedPolicyTester{
		bundleMap: m,
		items:     []resolvedPolicyTesterItem{},
		conf:      conf,
	}
}

type resolvedPolicyTesterItem interface {
	testIt(t *testing.T, resolvedPolicy *policy.ResolvedPolicy)
}

type resolvedPolicyTester struct {
	bundleMap *policy.PolicyBundleMap
	items     []resolvedPolicyTesterItem
	conf      mqlc.CompilerConfig
}

func (r *resolvedPolicyTester) doTest(t *testing.T, rp *policy.ResolvedPolicy) {
	for _, item := range r.items {
		item.testIt(t, rp)
	}
}

func (r *resolvedPolicyTester) ExecutesQuery(mrn string) *resolvedPolicyTesterExecutesQueryBuilder {
	item := &resolvedPolicyTesterExecutesQueryBuilder{tester: r, mrn: mrn}
	r.items = append(r.items, item)
	return item
}

func (r *resolvedPolicyTester) DoesNotExecutesQuery(mrn string) {
	item := &resolvedPolicyTesterExecutesQueryBuilder{tester: r, mrn: mrn, doesNotExecute: true}
	r.items = append(r.items, item)
}

type resolvedPolicyTesterExecutesQueryBuilder struct {
	tester         *resolvedPolicyTester
	mrn            string
	datapoints     *[]string
	props          *map[string]string
	doesNotExecute bool
}

func (r *resolvedPolicyTesterExecutesQueryBuilder) WithProps(props map[string]string) *resolvedPolicyTesterExecutesQueryBuilder {
	r.props = &props
	return r
}

func (r *resolvedPolicyTesterExecutesQueryBuilder) testIt(t *testing.T, rp *policy.ResolvedPolicy) {
	q := r.tester.bundleMap.Queries[r.mrn]
	require.NotNilf(t, q, "query not found in bundle: %s", r.mrn)
	codeId := q.CodeId
	require.NotEmptyf(t, codeId, "query %s doesn't have code id", r.mrn)

	eq := rp.ExecutionJob.Queries[codeId]
	if r.doesNotExecute {
		require.Nil(t, eq, "query %s should not be executed", r.mrn)
		return
	}
	require.NotNilf(t, eq, "query %s not found in ExecutionJob", r.mrn)

	if r.datapoints != nil {
		require.ElementsMatchf(t, *r.datapoints, eq.Datapoints, "datapoints mismatch for query %q", r.mrn)
	}

	if r.props != nil {
		require.Lenf(t, eq.Properties, len(*r.props), "properties mismatch for query %q", r.mrn)
		for propName, mql := range *r.props {
			// Compile the property
			codeBundle, err := mqlc.Compile(mql, nil, r.tester.conf)
			require.NoErrorf(t, err, "failed to compile property %q for query %q", propName, r.mrn)
			propCodeId := codeBundle.CodeV2.Id
			require.NotEmptyf(t, propCodeId, "property %s doesn't have code id", propName)
			propEq := rp.ExecutionJob.Queries[propCodeId]
			require.NotNilf(t, propEq, "property %q not found in ExecutionJob with code id %q", propName, propCodeId)
			require.Lenf(t, propEq.Datapoints, 1, "property %q should have exactly one datapoint", propName)
			propDatapoint := propEq.Datapoints[0]
			require.Equalf(t, eq.Properties[propName], propDatapoint, "property %q value mismatch", propName)
		}
	}
}

type resolvedPolicyTesterReportingJobNotifiesBuilder struct {
	rjTester          *resolvedPolicyTesterReportingJobBuilder
	childMrn          string
	childMrnForCodeId string
	parent            string
	impact            *policy.Impact
	impactSet         bool
}

func (r *resolvedPolicyTesterReportingJobNotifiesBuilder) WithImpact(impact *policy.Impact) *resolvedPolicyTesterReportingJobNotifiesBuilder {
	r.impact = impact
	r.impactSet = true
	return r
}

func findReportingJobByQrId(rp *policy.ResolvedPolicy, qrId string) *policy.ReportingJob {
	for _, rj := range rp.CollectorJob.ReportingJobs {
		if rj.QrId == qrId {
			return rj
		}
	}
	return nil
}

func (r *resolvedPolicyTesterReportingJobNotifiesBuilder) testIt(t *testing.T, rp *policy.ResolvedPolicy) {
	var qrId string
	var extraInfo string
	mrnsMatchesQrId := false
	if r.childMrn != "" {
		qrId = r.childMrn
		mrnsMatchesQrId = true
	} else {
		q := r.rjTester.tester.bundleMap.Queries[r.childMrnForCodeId]
		require.NotNilf(t, q, "query not found in bundle: %s", r.childMrnForCodeId)
		require.NotEmptyf(t, q.CodeId, "query %s doesn't have code id", r.childMrnForCodeId)
		qrId = q.CodeId
		extraInfo = " (" + r.childMrnForCodeId + ")"
	}
	childRj := findReportingJobByQrId(rp, qrId)
	require.NotNilf(t, childRj, "child reporting job %s%s not found", qrId, extraInfo)

	if mrnsMatchesQrId {
		require.Equalf(t, []string{qrId}, childRj.Mrns, "child reporting job %s%s mrns mismatch", qrId, extraInfo)
	}

	parentRj := findReportingJobByQrId(rp, r.parent)
	require.NotNilf(t, parentRj, "parent reporting job %s not found", r.parent)
	require.Containsf(t, childRj.Notify, parentRj.Uuid, "child reporting job %s%s doesn't notify parent reporting job %s", qrId, extraInfo, r.parent)

	require.Containsf(t, parentRj.ChildJobs, childRj.Uuid, "parent reporting job %s doesn't have child reporting job %s%s", r.parent, qrId, extraInfo)
	if r.impactSet {
		require.EqualExportedValuesf(t, r.impact, parentRj.ChildJobs[childRj.Uuid], "impact mismatch for child reporting job %s%s", qrId, extraInfo)
	}
}

type resolvedPolicyTesterReportingJobBuilder struct {
	tester        *resolvedPolicyTester
	mrn           string
	mrnForCodeId  string
	typ           *policy.ReportingJob_Type
	scoringSystem *policy.ScoringSystem
	notifies      []*resolvedPolicyTesterReportingJobNotifiesBuilder
	notifiesSet   bool
	doesNotExist  bool
}

func (r *resolvedPolicyTester) CodeIdReportingJobForMrn(mrn string) *resolvedPolicyTesterReportingJobBuilder {
	var item *resolvedPolicyTesterReportingJobBuilder
	for _, existing := range r.items {
		if existingItem, ok := existing.(*resolvedPolicyTesterReportingJobBuilder); ok && existingItem.mrnForCodeId == mrn {
			item = existingItem
			break
		}
	}
	if item == nil {
		item = &resolvedPolicyTesterReportingJobBuilder{tester: r, mrnForCodeId: mrn}
		r.items = append(r.items, item)
	}

	return item
}

func (r *resolvedPolicyTester) ReportingJobByMrn(mrn string) *resolvedPolicyTesterReportingJobBuilder {
	var item *resolvedPolicyTesterReportingJobBuilder
	for _, existing := range r.items {
		if existingItem, ok := existing.(*resolvedPolicyTesterReportingJobBuilder); ok && existingItem.mrn == mrn {
			item = existingItem
			break
		}
	}
	if item == nil {
		item = &resolvedPolicyTesterReportingJobBuilder{tester: r, mrn: mrn}
		r.items = append(r.items, item)
	}
	return item
}

func (r *resolvedPolicyTesterReportingJobBuilder) DoesNotExist() {
	r.doesNotExist = true
}

func (r *resolvedPolicyTesterReportingJobBuilder) WithType(typ policy.ReportingJob_Type) *resolvedPolicyTesterReportingJobBuilder {
	r.typ = &typ
	return r
}

func (r *resolvedPolicyTesterReportingJobBuilder) Notifies(qrId string) *resolvedPolicyTesterReportingJobNotifiesBuilder {
	n := &resolvedPolicyTesterReportingJobNotifiesBuilder{rjTester: r, childMrnForCodeId: r.mrnForCodeId, childMrn: r.mrn, parent: qrId}
	r.notifies = append(r.notifies, n)
	r.notifiesSet = true
	return n
}

func (r *resolvedPolicyTesterReportingJobBuilder) WithScoringSystem(scoringSystem policy.ScoringSystem) *resolvedPolicyTesterReportingJobBuilder {
	r.scoringSystem = &scoringSystem
	return r
}

func (r *resolvedPolicyTesterReportingJobBuilder) testIt(t *testing.T, rp *policy.ResolvedPolicy) {
	var qrId string
	var extraInfo string
	if r.mrn != "" {
		qrId = r.mrn
	} else {
		q := r.tester.bundleMap.Queries[r.mrnForCodeId]
		require.NotNilf(t, q, "query not found in bundle: %s", r.mrnForCodeId)
		require.NotEmptyf(t, q.CodeId, "query %s doesn't have code id", r.mrnForCodeId)
		qrId = q.CodeId
		extraInfo = " (" + r.mrnForCodeId + ")"
	}

	rj := findReportingJobByQrId(rp, qrId)
	if r.doesNotExist {
		require.Nilf(t, rj, "reporting job %s%s should not exist", qrId, extraInfo)
		return
	}
	require.NotNilf(t, rj, "reporting job %s%s not found", qrId, extraInfo)

	if r.typ != nil {
		require.Equalf(t, *r.typ, rj.Type, "reporting job %s%s type mismatch", qrId, extraInfo)
	}

	if r.scoringSystem != nil {
		require.Equalf(t, *r.scoringSystem, rj.ScoringSystem, "reporting job %s%s scoring system mismatch", qrId, extraInfo)
	}

	if r.notifiesSet {
		for _, n := range r.notifies {
			n.testIt(t, rp)
		}
		require.Len(t, rj.Notify, len(r.notifies), "reporting job uuid=%s qrId=%s%s notify mismatch", rj.Uuid, qrId, extraInfo)
	}
}

func TestResolveV2_EmptyPolicy(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	t.Run("resolve w/o filters", func(t *testing.T) {
		_, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn: policyMrn("policy1"),
		})
		assert.EqualError(t, err, "rpc error: code = InvalidArgument desc = asset doesn't support any policies")
	})

	t.Run("resolve with empty filters", func(t *testing.T) {
		_, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    policyMrn("policy1"),
			AssetFilters: []*policy.Mquery{{}},
		})
		assert.EqualError(t, err, "failed to compile query: failed to compile query '': query is not implemented ''")
	})

	t.Run("resolve with random filters", func(t *testing.T) {
		_, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    policyMrn("policy1"),
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		assert.EqualError(t, err,
			"rpc error: code = InvalidArgument desc = asset isn't supported by any policies\n"+
				"policies didn't provide any filters\n"+
				"asset supports: true\n")
	})
}

func TestResolveV2_SimplePolicy(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check1
      mql: asset.name == props.name
      props:
      - uid: name
        mql: return "definitely not the asset name"
    queries:
    - uid: query1
      mql: asset{*}
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	t.Run("resolve with correct filters", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    policyMrn("policy1"),
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)
		require.Len(t, rp.ExecutionJob.Queries, 3)
		require.Len(t, rp.Filters, 1)
		require.Len(t, rp.CollectorJob.ReportingJobs, 5)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("query1"))
		rpTester.
			ExecutesQuery(queryMrn("check1")).
			WithProps(map[string]string{"name": `return "definitely not the asset name"`})
		rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies(queryMrn("check1"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("query1")).Notifies(queryMrn("query1"))
		rpTester.ReportingJobByMrn(queryMrn("check1")).Notifies("root")
		rpTester.ReportingJobByMrn(queryMrn("query1")).Notifies("root")

		rpTester.doTest(t, rp)
	})

	t.Run("resolve with many filters (one is correct)", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn: policyMrn("policy1"),
			AssetFilters: []*policy.Mquery{
				{Mql: "asset.family.contains(\"linux\")"},
				{Mql: "true"},
				{Mql: "asset.family.contains(\"windows\")"},
			},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)
	})

	t.Run("resolve with incorrect filters", func(t *testing.T) {
		_, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn: policyMrn("policy1"),
			AssetFilters: []*policy.Mquery{
				{Mql: "asset.family.contains(\"linux\")"},
				{Mql: "false"},
				{Mql: "asset.family.contains(\"windows\")"},
			},
		})
		assert.EqualError(t, err,
			"rpc error: code = InvalidArgument desc = asset isn't supported by any policies\n"+
				"policies support: true\n"+
				"asset supports: asset.family.contains(\"linux\"), asset.family.contains(\"windows\"), false\n")
	})
}

func TestResolveV2_PolicyWithImpacts(t *testing.T) {
	// For impacts, we always find the worst impact specified for a query in a policy bundle.
	// All instances of the query use that impact
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- owner_mrn: //test.sth
  mrn: //test.sth
  groups:
  - policies:
    - uid: policy1
    - uid: policy2
      action: 4
- uid: policy1
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check1
    - uid: check2
      impact: 10
    - uid: check3
      impact: 60
    queries:
    - uid: query1
- uid: policy2
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check2
      impact: 5
    - uid: check3
      impact: 80
queries:
- uid: check1
  mql: asset.name == props.name
  props:
  - uid: name
    mql: return "definitely not the asset name"
- uid: check2
  mql: true == false
  impact: 70
- uid: check3
  mql: true == true
  impact: 9
- uid: query1
  mql: asset{*}
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1"), policyMrn("policy2")}},
	}, []*policy.Bundle{b})

	t.Run("resolve with correct filters", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "//test.sth",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("query1"))
		rpTester.
			ExecutesQuery(queryMrn("check1")).
			WithProps(map[string]string{"name": `return "definitely not the asset name"`})
		rpTester.ExecutesQuery(queryMrn("check2"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies(queryMrn("check1"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("check2")).Notifies(queryMrn("check2")).WithImpact(&policy.Impact{Value: &policy.ImpactValue{Value: 70}})
		rpTester.CodeIdReportingJobForMrn(queryMrn("check3")).Notifies(queryMrn("check3")).WithImpact(&policy.Impact{Value: &policy.ImpactValue{Value: 80}})
		rpTester.CodeIdReportingJobForMrn(queryMrn("query1")).Notifies(queryMrn("query1"))
		// The same worst impact also lands on the check -> policy edges, so the
		// policy's score calculator can tell a medium check from a critical one.
		rpTester.ReportingJobByMrn(queryMrn("check1")).Notifies(policyMrn("policy1")).WithImpact(nil)
		rpTester.ReportingJobByMrn(queryMrn("check2")).Notifies(policyMrn("policy1")).
			WithImpact(&policy.Impact{Value: &policy.ImpactValue{Value: 70}})
		rpTester.ReportingJobByMrn(queryMrn("check3")).Notifies(policyMrn("policy1")).
			WithImpact(&policy.Impact{Value: &policy.ImpactValue{Value: 80}})
		rpTester.ReportingJobByMrn(queryMrn("query1")).Notifies(policyMrn("policy1")).
			WithImpact(&policy.Impact{Scoring: policy.ScoringSystem_IGNORE_SCORE, Action: policy.Action_IGNORE})
		rpTester.ReportingJobByMrn(queryMrn("check2")).Notifies(policyMrn("policy2")).
			WithImpact(&policy.Impact{Value: &policy.ImpactValue{Value: 70}})
		rpTester.ReportingJobByMrn(queryMrn("check3")).Notifies(policyMrn("policy2")).
			WithImpact(&policy.Impact{Value: &policy.ImpactValue{Value: 80}})

		rpTester.doTest(t, rp)
	})
}

func TestResolveV2_PolicyWithScoringSystem(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- owner_mrn: //test.sth
  mrn: //test.sth
  groups:
  - policies:
    - uid: policy1
- uid: policy1
  scoring_system: highest impact
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check1
      mql: asset.name == props.name
      props:
      - uid: name
        mql: return "definitely not the asset name"
    queries:
    - uid: query1
      mql: asset{*}
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	t.Run("resolve with correct filters", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "//test.sth",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("query1"))
		rpTester.
			ExecutesQuery(queryMrn("check1")).
			WithProps(map[string]string{"name": `return "definitely not the asset name"`})
		rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies(queryMrn("check1"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("query1")).Notifies(queryMrn("query1"))
		rpTester.ReportingJobByMrn(queryMrn("check1")).Notifies(policyMrn("policy1"))
		rpTester.ReportingJobByMrn(queryMrn("query1")).Notifies(policyMrn("policy1"))
		rpTester.ReportingJobByMrn(policyMrn("policy1")).WithScoringSystem(policy.ScoringSystem_WORST).Notifies("root")

		rpTester.doTest(t, rp)
	})
}

func TestResolveV2_PolicyWithScoringSystemOverride(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- owner_mrn: //test.sth
  mrn: //test.sth
  groups:
  - policies:
    - uid: policy1
      scoring_system: banded
- uid: policy1
  scoring_system: highest impact
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check1
      mql: asset.name == props.name
      props:
      - uid: name
        mql: return "definitely not the asset name"
    queries:
    - uid: query1
      mql: asset{*}
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	t.Run("resolve with correct filters", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "//test.sth",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("query1"))
		rpTester.
			ExecutesQuery(queryMrn("check1")).
			WithProps(map[string]string{"name": `return "definitely not the asset name"`})
		rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies(queryMrn("check1"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("query1")).Notifies(queryMrn("query1"))
		rpTester.ReportingJobByMrn(queryMrn("check1")).Notifies(policyMrn("policy1"))
		rpTester.ReportingJobByMrn(queryMrn("query1")).Notifies(policyMrn("policy1"))
		rpTester.ReportingJobByMrn(policyMrn("policy1")).WithScoringSystem(policy.ScoringSystem_BANDED).Notifies("root")

		rpTester.doTest(t, rp)
	})
}

func TestResolveV2_PolicyActionIgnore(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- owner_mrn: //test.sth
  mrn: //test.sth
  groups:
  - policies:
    - uid: policy-active
    - uid: policy-ignored
      action: 4
- uid: policy-active
  owner_mrn: //test.sth
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check1
      mql: asset.name == "definitely not the asset name"
    queries:
    - uid: query1
      mql: asset.arch
- uid: policy-ignored
  owner_mrn: //test.sth
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check1
      mql: asset.name == "definitely not the asset name"
    queries:
    - uid: query1
      mql: asset.arch
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy-active"), policyMrn("policy-ignored")}},
	}, []*policy.Bundle{b})

	t.Run("resolve with ignored policy", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "//test.sth",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("query1"))
		rpTester.ExecutesQuery(queryMrn("check1"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies(queryMrn("check1"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("query1")).Notifies(queryMrn("query1"))
		rpTester.ReportingJobByMrn(queryMrn("check1")).Notifies(policyMrn("policy-active"))
		rpTester.ReportingJobByMrn(queryMrn("query1")).Notifies(policyMrn("policy-active"))
		rpTester.ReportingJobByMrn(queryMrn("check1")).Notifies(policyMrn("policy-ignored"))
		rpTester.ReportingJobByMrn(queryMrn("query1")).Notifies(policyMrn("policy-ignored"))
		rpTester.ReportingJobByMrn(policyMrn("policy-active")).Notifies("root")
		rpTester.ReportingJobByMrn(policyMrn("policy-ignored")).Notifies("root").WithImpact(&policy.Impact{Scoring: policy.ScoringSystem_IGNORE_SCORE, Action: policy.Action_IGNORE})

		rpTester.doTest(t, rp)
	})
}

// A policy assigned with action IGNORE (preview) is excepted as a whole: the
// checks only it includes are excepted too, even though the IGNORE_SCORE edge
// sits on the policy and not on them. A check that an active policy also
// includes still counts.
func TestResolveV2_PolicyActionIgnore_ExceptsItsChecks(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- owner_mrn: //test.sth
  mrn: //test.sth
  groups:
  - policies:
    - uid: policy-active
    - uid: policy-ignored
      action: 4
- uid: policy-active
  owner_mrn: //test.sth
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check-shared
      mql: asset.name == "definitely not the asset name"
- uid: policy-ignored
  owner_mrn: //test.sth
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check-shared
      mql: asset.name == "definitely not the asset name"
    - uid: check-ignored-only
      mql: asset.arch == "definitely not the asset arch"
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy-active"), policyMrn("policy-ignored")}},
	}, []*policy.Bundle{b})

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn:    "//test.sth",
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)
	require.NotNil(t, rp)

	excepted := rp.ExceptedQrIds()
	require.Contains(t, excepted, policyMrn("policy-ignored"))
	require.Contains(t, excepted, queryMrn("check-ignored-only"))
	require.NotContains(t, excepted, queryMrn("check-shared"))
	require.NotContains(t, excepted, policyMrn("policy-active"))
}

func TestResolveV2_PolicyActionScoringSystem(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- owner_mrn: //test.sth
  mrn: //test.sth
  groups:
  - policies:
    - uid: policy-active
      scoring_system: 6
    - uid: policy-ignored
      action: 4
- uid: policy-active
  owner_mrn: //test.sth
  scoring_system: 2
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check1
      mql: asset.name == "definitely not the asset name"
    queries:
    - uid: query1
      mql: asset.arch
- uid: policy-ignored
  owner_mrn: //test.sth
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check1
      mql: asset.name == "definitely not the asset name"
    queries:
    - uid: query1
      mql: asset.arch
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy-active"), policyMrn("policy-ignored")}},
	}, []*policy.Bundle{b})

	t.Run("resolve with scoring system", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "//test.sth",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("query1"))
		rpTester.ExecutesQuery(queryMrn("check1"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies(queryMrn("check1"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("query1")).Notifies(queryMrn("query1"))
		rpTester.ReportingJobByMrn(queryMrn("check1")).Notifies(policyMrn("policy-active"))
		rpTester.ReportingJobByMrn(queryMrn("query1")).Notifies(policyMrn("policy-active"))
		rpTester.ReportingJobByMrn(queryMrn("check1")).Notifies(policyMrn("policy-ignored"))
		rpTester.ReportingJobByMrn(queryMrn("query1")).Notifies(policyMrn("policy-ignored"))
		rpTester.ReportingJobByMrn(policyMrn("policy-active")).WithScoringSystem(policy.ScoringSystem_BANDED).Notifies("root")
		rpTester.ReportingJobByMrn(policyMrn("policy-ignored")).Notifies("root").WithImpact(&policy.Impact{Scoring: policy.ScoringSystem_IGNORE_SCORE, Action: policy.Action_IGNORE})

		rpTester.doTest(t, rp)
	})
}

func TestResolveV2_IgnoredQuery(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy-1
  owner_mrn: //test.sth
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check1
      mql: 1 == 1
- mrn: asset1
  owner_mrn: //test.sth
  groups:
  - policies:
    - uid: policy-1
  - checks:
    - uid: check1
      action: 4
`)

	_, srv, err := inmemory.NewServices(providers.DefaultRuntime())
	require.NoError(t, err)

	_, err = srv.SetBundle(ctx, b)
	require.NoError(t, err)

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn:    "asset1",
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})

	require.NoError(t, err)
	require.NotNil(t, rp)

	rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
	rpTester.ExecutesQuery(queryMrn("check1"))
	rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies(queryMrn("check1"))
	rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies("policy-1").WithImpact(&policy.Impact{Scoring: policy.ScoringSystem_IGNORE_SCORE, Action: policy.Action_IGNORE})
	rpTester.ReportingJobByMrn(policyMrn("policy-1")).Notifies("root")
}

func TestResolveV2_Frameworks(t *testing.T) {
	ctx := context.Background()
	bundleStr := `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - filters: "true"
    checks:
    - uid: check-fail
      mql: 1 == 2
    - uid: check-pass-1
      mql: 1 == 1
    - uid: check-pass-2
      mql: 2 == 2
    queries:
    - uid: active-query
      title: users
      mql: users
    - uid: active-query-2
      title: users length
      mql: users.length
    - uid: check-overlap
      title: overlaps with check
      mql: 1 == 1
- uid: policy-inactive
  groups:
  - filters: "false"
    checks:
    - uid: inactive-fail
      mql: 1 == 2
    - uid: inactive-pass
      mql: 1 == 1
    - uid: inactive-pass-2
      mql: 2 == 2
    queries:
    - uid: inactive-query
      title: users group
      mql: users { group}
frameworks:
- uid: framework1
  name: framework1
  groups:
  - title: group1
    controls:
    - uid: control1
      title: control1
    - uid: control2
      title: control2
    - uid: control3
      title: control3
    - uid: control4
      title: control4
    - uid: control5
      title: control5
- uid: framework2
  name: framework2
  groups:
  - title: group1
    controls:
    - uid: control1
      title: control1
    - uid: control2
      title: control2
- uid: parent-framework
  dependencies:
  - mrn: ` + frameworkMrn("framework1") + `

framework_maps:
- uid: framework-map1
  framework_owner:
    uid: framework1
  policy_dependencies:
  - uid: policy1
  controls:
  - uid: control1
    checks:
    - uid: check-pass-1
    queries:
    - uid: active-query
    - uid: active-query-2
  - uid: control2
    checks:
    - uid: check-pass-2
    - uid: check-fail
  - uid: control4
    controls:
    - uid: control1
- uid: framework-map2
  framework_owner:
    uid: framework1
  policy_dependencies:
  - uid: policy1
  controls:
  - uid: control4
    controls:
    - uid: control1
  - uid: control5
    controls:
    - uid: control1
`

	t.Run("resolve with correct filters", func(t *testing.T) {
		b := parseBundle(t, bundleStr)

		srv := initResolver(t, []*testAsset{
			{asset: "asset1", policies: []string{policyMrn("policy1"), policyMrn("policy-inactive")}, frameworks: []string{frameworkMrn("parent-framework")}},
		}, []*policy.Bundle{b})

		bundle, err := srv.GetBundle(ctx, &policy.Mrn{Mrn: "asset1"})
		require.NoError(t, err)

		bundleMap, err := bundle.Compile(ctx, conf.Schema, nil)
		require.NoError(t, err)

		mrnToQueryId := map[string]string{}
		for _, q := range bundleMap.Queries {
			mrnToQueryId[q.Mrn] = q.CodeId
		}

		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "asset1",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("check-fail"))
		rpTester.ExecutesQuery(queryMrn("check-pass-1"))
		rpTester.ExecutesQuery(queryMrn("check-pass-2"))
		rpTester.ExecutesQuery(queryMrn("active-query"))
		rpTester.ExecutesQuery(queryMrn("active-query-2"))
		rpTester.ExecutesQuery(queryMrn("check-overlap"))

		rpTester.CodeIdReportingJobForMrn(queryMrn("check-fail")).Notifies(queryMrn("check-fail"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("check-fail")).Notifies(controlMrn("control2"))
		rpTester.ReportingJobByMrn(queryMrn("check-fail")).Notifies(policyMrn("policy1"))

		rpTester.CodeIdReportingJobForMrn(queryMrn("check-pass-1")).Notifies(queryMrn("check-pass-1"))
		// This is a limitation of the test framework. We lookup the code id from check-pass-1 because
		// we need 1 tester that has all the notifies
		rpTester.CodeIdReportingJobForMrn(queryMrn("check-pass-1")).Notifies(queryMrn("check-overlap"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("check-pass-1")).Notifies(controlMrn("control1"))
		rpTester.ReportingJobByMrn(queryMrn("check-pass-1")).Notifies(policyMrn("policy1"))

		rpTester.CodeIdReportingJobForMrn(queryMrn("check-pass-2")).Notifies(queryMrn("check-pass-2"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("check-pass-2")).Notifies(controlMrn("control2"))
		rpTester.ReportingJobByMrn(queryMrn("check-pass-2")).Notifies(policyMrn("policy1"))

		rpTester.CodeIdReportingJobForMrn(queryMrn("active-query")).Notifies(queryMrn("active-query"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("active-query")).Notifies(controlMrn("control1")).WithImpact(&policy.Impact{Scoring: policy.ScoringSystem_IGNORE_SCORE, Action: policy.Action_IGNORE})
		rpTester.ReportingJobByMrn(queryMrn("active-query")).Notifies(policyMrn("policy1"))

		rpTester.CodeIdReportingJobForMrn(queryMrn("active-query-2")).Notifies(queryMrn("active-query-2"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("active-query-2")).Notifies(controlMrn("control1")).WithImpact(&policy.Impact{Scoring: policy.ScoringSystem_IGNORE_SCORE, Action: policy.Action_IGNORE})
		rpTester.ReportingJobByMrn(queryMrn("active-query-2")).Notifies(policyMrn("policy1"))

		rpTester.ReportingJobByMrn(queryMrn("check-overlap")).Notifies(policyMrn("policy1"))

		rpTester.ReportingJobByMrn(controlMrn("control1")).Notifies(controlMrn("control4"))
		rpTester.ReportingJobByMrn(controlMrn("control1")).Notifies(controlMrn("control5"))
		rpTester.ReportingJobByMrn(controlMrn("control1")).Notifies(frameworkMrn("framework1"))
		rpTester.ReportingJobByMrn(controlMrn("control2")).Notifies(frameworkMrn("framework1"))
		rpTester.ReportingJobByMrn(controlMrn("control4")).Notifies(frameworkMrn("framework1"))

		rpTester.ReportingJobByMrn(policyMrn("policy1")).Notifies("root")
		rpTester.ReportingJobByMrn(frameworkMrn("framework1")).Notifies(frameworkMrn("parent-framework"))
		rpTester.ReportingJobByMrn(frameworkMrn("parent-framework")).Notifies("root")

		rpTester.doTest(t, rp)
	})

	t.Run("test resolving with inactive data queries", func(t *testing.T) {
		// test that creating a bundle with inactive data queries  (where the packs/policies are inactive)
		// will still end up in a successfully resolved policy for the asset
		bundleStr := `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - filters: "true"
    queries:
    - uid: active-query
      title: users
      mql: users
- uid: policy-inactive
  groups:
  - filters: "false"
    queries:
    - uid: inactive-query
      title: users group
      mql: users { group}
frameworks:
- uid: framework1
  name: framework1
  groups:
  - title: group1
    controls:
    - uid: control1
      title: control1
    - uid: control2
      title: control2
- uid: parent-framework
  dependencies:
  - mrn: ` + frameworkMrn("framework1") + `

framework_maps:
- uid: framework-map1
  framework_owner:
    uid: framework1
  policy_dependencies:
  - uid: policy1
  - uid: policy-inactive
  controls:
  - uid: control1
    queries:
    - uid: active-query
  - uid: control2
    queries:
    - uid: inactive-query
`
		b := parseBundle(t, bundleStr)

		// we do not activate policy-inactive, which means that its query should not get executed
		srv := initResolver(t, []*testAsset{
			{asset: "asset1", policies: []string{policyMrn("policy1")}, frameworks: []string{frameworkMrn("parent-framework")}},
		}, []*policy.Bundle{b})

		bundle, err := srv.GetBundle(ctx, &policy.Mrn{Mrn: "asset1"})
		require.NoError(t, err)

		bundleMap, err := bundle.Compile(ctx, conf.Schema, nil)
		require.NoError(t, err)

		mrnToQueryId := map[string]string{}
		for _, q := range bundleMap.Queries {
			mrnToQueryId[q.Mrn] = q.CodeId
		}

		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "asset1",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("active-query"))

		rpTester.CodeIdReportingJobForMrn(queryMrn("active-query")).Notifies(queryMrn("active-query"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("active-query")).Notifies(controlMrn("control1"))
		rpTester.ReportingJobByMrn(queryMrn("active-query")).Notifies(policyMrn("policy1"))

		rpTester.ReportingJobByMrn(controlMrn("control1")).Notifies(frameworkMrn("framework1"))

		rpTester.ReportingJobByMrn(frameworkMrn("framework1")).Notifies(frameworkMrn("parent-framework"))
		rpTester.ReportingJobByMrn(frameworkMrn("parent-framework")).Notifies("root")
		rpTester.ReportingJobByMrn(policyMrn("policy1")).Notifies("root")

		rpTester.doTest(t, rp)
	})

	t.Run("test resolving with non-matching data queries", func(t *testing.T) {
		// test that creating a bundle with active data queries that do not match the asset, based on the
		// policy asset filters, will still create a resolved policy for the asset
		bundleStr := `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - filters: "false"
    queries:
    - uid: query-1
      title: users
      mql: users
- uid: policy2
  groups:
  - filters: "true"
    queries:
    - uid: query-2
      title: users length
      mql: users.length

frameworks:
- uid: framework1
  name: framework1
  groups:
  - title: group1
    controls:
    - uid: control1
      title: control1
- uid: parent-framework
  dependencies:
  - mrn: ` + frameworkMrn("framework1") + `

framework_maps:
- uid: framework-map1
  framework_owner:
    uid: framework1
  policy_dependencies:
  - uid: policy1
  - uid: policy2
  controls:
  - uid: control1
    queries:
    - uid: query-1
    - uid: query-2
`
		b := parseBundle(t, bundleStr)

		srv := initResolver(t, []*testAsset{
			{asset: "asset1", policies: []string{policyMrn("policy1"), policyMrn("policy2")}, frameworks: []string{frameworkMrn("parent-framework")}},
		}, []*policy.Bundle{b})

		bundle, err := srv.GetBundle(ctx, &policy.Mrn{Mrn: "asset1"})
		require.NoError(t, err)

		bundleMap, err := bundle.Compile(ctx, conf.Schema, nil)
		require.NoError(t, err)

		mrnToQueryId := map[string]string{}
		for _, q := range bundleMap.Queries {
			mrnToQueryId[q.Mrn] = q.CodeId
		}

		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "asset1",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("query-2"))

		rpTester.ReportingJobByMrn(queryMrn("query-1")).DoesNotExist()

		rpTester.CodeIdReportingJobForMrn(queryMrn("query-2")).Notifies(queryMrn("query-2"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("query-2")).Notifies(controlMrn("control1"))
		rpTester.ReportingJobByMrn(queryMrn("query-2")).Notifies(policyMrn("policy2"))

		rpTester.ReportingJobByMrn(controlMrn("control1")).Notifies(frameworkMrn("framework1"))

		rpTester.ReportingJobByMrn(frameworkMrn("framework1")).Notifies(frameworkMrn("parent-framework"))
		rpTester.ReportingJobByMrn(frameworkMrn("parent-framework")).Notifies("root")
		rpTester.ReportingJobByMrn(policyMrn("policy2")).Notifies("root")

		rpTester.doTest(t, rp)
	})

	t.Run("test checksumming", func(t *testing.T) {
		bInitial := parseBundle(t, bundleStr)

		srv := initResolver(t, []*testAsset{
			{asset: "asset1", policies: []string{policyMrn("policy1")}, frameworks: []string{frameworkMrn("parent-framework")}},
		}, []*policy.Bundle{bInitial})

		rpInitial, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "asset1",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rpInitial)

		bFrameworkUpdate := parseBundle(t, bundleStr)
		bFrameworkUpdate.Frameworks[0].Groups[0].Controls = bFrameworkUpdate.Frameworks[0].Groups[0].Controls[:2]

		srv = initResolver(t, []*testAsset{
			{asset: "asset1", policies: []string{policyMrn("policy1")}, frameworks: []string{frameworkMrn("parent-framework")}},
		}, []*policy.Bundle{bFrameworkUpdate})

		rpFrameworkUpdate, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "asset1",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rpFrameworkUpdate)

		require.NotEqual(t, rpInitial.GraphExecutionChecksum, rpFrameworkUpdate.GraphExecutionChecksum)
	})
}

// TestResolve_PoliciesMatchingAgainstIncorrectPlatform tests that policies are not matched against
// assets that do not match the asset filter. It was possible that the reporting structure had
// a node for the policy, but no actual reporting job for it. To the user, this could look
// like the policy was executed. The issue was that a policy was considered matching if either
// the groups or any of its queries filters matched. This tests to ensure that if the policies
// group filtered it out, it doesn't show up in the reporting structure
func TestResolveV2_PoliciesMatchingAgainstIncorrectPlatform(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check1
- uid: policy2
  groups:
  - type: chapter
    filters: "false"
    checks:
    - uid: check2
- uid: pack1
  groups:
  - type: chapter
    filters: "true"
    queries:
    - uid: dataquery1
- uid: pack2
  groups:
  - type: chapter
    filters: "false"
    queries:
    - uid: dataquery2

queries:
- uid: check1
  title: check1
  mql: true
- uid: check2
  title: check2
  filters: |
    true
  mql: |
    1 == 1
- uid: dataquery1
  title: dataquery1
  mql: |
    asset.name
- uid: dataquery2
  title: dataquery2
  filters: |
    true
  mql: |
    asset.version
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1"), policyMrn("policy2"), policyMrn("pack1"), policyMrn("pack2")}},
	}, []*policy.Bundle{b})

	t.Run("resolve with correct filters", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "asset1",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())

		rpTester.ReportingJobByMrn(policyMrn("policy2")).DoesNotExist()
		rpTester.ReportingJobByMrn(policyMrn("pack2")).DoesNotExist()

		rpTester.doTest(t, rp)
	})
}

func TestResolveV2_NeverPruneRoot(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - type: chapter
    filters: "false"
    checks:
    - uid: check1

queries:
- uid: check1
  title: check1
  filters: |
    true
  mql: |
    1 == 1
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn:    "asset1",
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)
	require.NotNil(t, rp)
}

func TestResolveV2_PoliciesMatchingFilters(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - type: chapter
    checks:
    - uid: check1
    - uid: check2
queries:
- uid: check1
  title: check1
  filters:
  - mql: asset.name == "asset1"
  - mql: asset.name == "asset2"
  mql: |
    asset.version
- uid: check2
  title: check2
  filters:
  - mql: |
      asset.name == "asset1"
      asset.name == "asset2"
  mql: |
    asset.platform
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	t.Run("resolve with correct filters", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "asset1",
			AssetFilters: []*policy.Mquery{{Mql: "asset.name == \"asset1\""}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())

		rpTester.ExecutesQuery(queryMrn("check1"))
		rpTester.DoesNotExecutesQuery(queryMrn("check2"))

		rpTester.doTest(t, rp)
	})
}

func TestResolveV2_TwoMrns(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - filters:
    - mql: asset.name == "asset1"
    checks:
    - uid: check1
      mql: asset.name == props.name
      props:
      - uid: name
        mql: return "definitely not the asset name"
    - uid: check2
      mql: asset.name == props.name
      props:
      - uid: name
        mql: return "definitely not the asset name"
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	t.Run("resolve two MRNs to one codeID matching filter", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    policyMrn("policy1"),
			AssetFilters: []*policy.Mquery{{Mql: "asset.name == \"asset1\""}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("check1"))
		rpTester.ExecutesQuery(queryMrn("check2"))

		rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies(queryMrn("check1"))
		// This is a limitation of the test framework. We lookup the code id from check-pass-1 because
		// we need 1 tester that has all the notifies
		rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies(queryMrn("check2"))

		rpTester.ReportingJobByMrn(queryMrn("check1")).Notifies("root")
		rpTester.ReportingJobByMrn(queryMrn("check2")).Notifies("root")

		rpTester.doTest(t, rp)
	})
}

func TestResolveV2_TwoMrns_FilterMismatch(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - checks:
    - uid: check1
      mql: asset.name == props.name
      props:
      - uid: name
        mql: return "definitely not the asset name"
      filters:
      - mql: asset.name == "asset1"
    - uid: check2
      mql: asset.name == props.name
      props:
      - uid: name
        mql: return "definitely not the asset name"
      filters:
      - mql: asset.name == "asset2"
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	t.Run("resolve two MRNs to one codeID matching filter", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    policyMrn("policy1"),
			AssetFilters: []*policy.Mquery{{Mql: "asset.name == \"asset1\""}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("check1"))

		rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies(queryMrn("check1"))
		rpTester.ReportingJobByMrn(queryMrn("check1")).Notifies("root")
		rpTester.ReportingJobByMrn(queryMrn("check2")).DoesNotExist()

		rpTester.doTest(t, rp)
	})
}

func TestResolveV2_TwoMrns_DataQueries(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - filters:
    - mql: asset.name == "asset1"
    checks:
    - uid: check1
      mql: asset.name == props.name
      props:
      - uid: name
        mql: return "definitely not the asset name"
  - queries:
    - uid: active-query
      title: users
      mql: users
    - uid: active-query-2
      title: users length
      mql: users
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	t.Run("resolve two MRNs to one codeID matching filter", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    policyMrn("policy1"),
			AssetFilters: []*policy.Mquery{{Mql: "asset.name == \"asset1\""}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("check1"))
		rpTester.ExecutesQuery(queryMrn("active-query"))
		rpTester.ExecutesQuery(queryMrn("active-query-2"))

		rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies(queryMrn("check1"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("active-query")).Notifies(queryMrn("active-query"))
		// This is a limitation of the test framework. We lookup the code id from active-query because
		// we need 1 tester that has all the notifies
		rpTester.CodeIdReportingJobForMrn(queryMrn("active-query")).Notifies(queryMrn("active-query-2"))

		rpTester.ReportingJobByMrn(queryMrn("check1")).Notifies("root")
		rpTester.ReportingJobByMrn(queryMrn("active-query")).Notifies("root")
		rpTester.ReportingJobByMrn(queryMrn("active-query-2")).Notifies("root")

		rpTester.doTest(t, rp)
	})
}

func TestResolveV2_TwoMrns_Variants(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - checks:
    - uid: check-variants
queries:
  - uid: check-variants
    variants:
      - uid: variant1
      - uid: variant2
  - uid: variant1
    mql: asset.name == "test1"
    filters: asset.family.contains("unix")
  - uid: variant2
    mql: asset.name == "test1"
    filters: asset.name == "asset1"
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	t.Run("resolve two variants to different codeIDs matching filter", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn: policyMrn("policy1"),
			AssetFilters: []*policy.Mquery{
				{Mql: "asset.name == \"asset1\""},
				{Mql: "asset.family.contains(\"unix\")"},
			},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("variant1"))
		rpTester.DoesNotExecutesQuery(queryMrn("variant2"))

		rpTester.CodeIdReportingJobForMrn(queryMrn("variant1")).Notifies(queryMrn("variant1"))
		rpTester.ReportingJobByMrn(queryMrn("variant1")).Notifies("check-variants")
		rpTester.ReportingJobByMrn(queryMrn("variant2")).DoesNotExist()
		rpTester.ReportingJobByMrn("check-variants").Notifies("root")
	})
}

func TestResolveV2_Variants(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
  - uid: example2
    name: Another policy
    version: "1.0.0"
    groups:
      # Additionally it defines some queries of its own
      - type: chapter
        title: Some uname infos
        queries:
          # In this case, we are using a shared query that is defined below
          - uid: uname
        checks:
          - uid: check-os
            variants:
              - uid: check-os-unix
              - uid: check-os-windows

queries:
  # This is a composed query which has two variants: one for unix type systems
  # and one for windows, where we don't run the additional argument.
  # If you run the "uname" query, it will pick matching sub-queries for you.
  - uid: uname
    title: Collect uname info
    variants:
      - uid: unix-uname
      - uid: windows-uname
  - uid: unix-uname
    mql: command("uname -a").stdout
    filters: asset.family.contains("unix")
  - uid: windows-uname
    mql: command("uname").stdout
    filters: asset.family.contains("windows")

  - uid: check-os-unix
    filters: asset.family.contains("unix")
    title: A check only run on Linux/macOS
    mql: users.contains(name == "root")
  - uid: check-os-windows
    filters: asset.family.contains("windows")
    title: A check only run on Windows
    mql: users.contains(name == "Administrator")`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("example2")}},
	}, []*policy.Bundle{b})

	_, err := srv.SetBundle(ctx, b)
	require.NoError(t, err)

	_, err = b.Compile(ctx, conf.Schema, nil)
	require.NoError(t, err)

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn:    policyMrn("example2"),
		AssetFilters: []*policy.Mquery{{Mql: "asset.family.contains(\"windows\")"}},
	})

	require.NoError(t, err)
	require.NotNil(t, rp)

	rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())

	rpTester.ExecutesQuery(queryMrn("windows-uname"))
	rpTester.ExecutesQuery(queryMrn("check-os-windows"))
	rpTester.DoesNotExecutesQuery(queryMrn("unix-uname"))
	rpTester.DoesNotExecutesQuery(queryMrn("check-os-unix"))

	rpTester.CodeIdReportingJobForMrn(queryMrn("windows-uname")).Notifies(queryMrn("windows-uname"))
	rpTester.ReportingJobByMrn(queryMrn("windows-uname")).Notifies(queryMrn("uname"))
	rpTester.ReportingJobByMrn(queryMrn("uname")).Notifies("root")

	rpTester.CodeIdReportingJobForMrn(queryMrn("check-os-windows")).Notifies(queryMrn("check-os-windows"))
	rpTester.ReportingJobByMrn(queryMrn("check-os-windows")).Notifies(queryMrn("check-os"))
	rpTester.ReportingJobByMrn(queryMrn("check-os")).Notifies("root")

	rpTester.doTest(t, rp)
}

func TestResolveV2_RiskFactors(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
queries:
- uid: query-1
  title: query-1
  mql: 3 == 3
- uid: query-2
  title: query-2
  mql: 1 == 2
policies:
  - name: testpolicy1
    uid: testpolicy1
    risk_factors:
    - uid: sshd-service
      magnitude: 0.9
    - uid: sshd-service-na
      action: 2
    groups:
    - filters: asset.name == "asset1"
      checks:
      - uid: query-1
      - uid: query-2
      policies:
      - uid: risk-factors-security
  - uid: risk-factors-security
    name: Mondoo Risk Factors analysis
    version: "1.0.0"
    risk_factors:
      - uid: sshd-service
        title: SSHd Service running
        indicator: asset-in-use
        magnitude: 0.6
        filters:
          - mql: |
              asset.name == "asset1"
        checks:
          - uid: sshd-service-running
            mql: 1 == 1
      - uid: sshd-service-na
        title: SSHd Service running
        indicator: asset-in-use
        magnitude: 0.5
        filters:
          - mql: |
              asset.name == "asset1"
        checks:
          - uid: sshd-service-running-na
            mql: 1 == 7
      - uid: not-matching
        title: Not Matching
        indicator: asset-in-use
        magnitude: 0.5
        filters:
          - mql: |
              asset.name == "asset2"
        checks:
          - uid: not-matching
            mql: true == false
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("testpolicy1")}},
	}, []*policy.Bundle{b})

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn:    "asset1",
		AssetFilters: []*policy.Mquery{{Mql: "asset.name == \"asset1\""}},
	})
	require.NoError(t, err)
	require.NotNil(t, rp)

	rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())

	rpTester.ExecutesQuery(queryMrn("query-1"))
	rpTester.ExecutesQuery(queryMrn("query-2"))
	rpTester.ExecutesQuery(queryMrn("sshd-service-running"))
	rpTester.DoesNotExecutesQuery(queryMrn("sshd-service-running-na"))
	rpTester.DoesNotExecutesQuery(queryMrn("not-matching"))
	rpTester.ReportingJobByMrn(queryMrn("sshd-service-running-na")).DoesNotExist()
	rpTester.ReportingJobByMrn(queryMrn("not-matching")).DoesNotExist()
	rpTester.ReportingJobByMrn(riskFactorMrn("not-matching")).DoesNotExist()

	rpTester.CodeIdReportingJobForMrn(queryMrn("query-1")).Notifies(queryMrn("query-1"))
	rpTester.CodeIdReportingJobForMrn(queryMrn("query-2")).Notifies(queryMrn("query-2"))

	// rpTester.CodeIdReportingJobForMrn(queryMrn("sshd-service-running")).Notifies(queryMrn("sshd-service-running"))
	rpTester.CodeIdReportingJobForMrn(queryMrn("sshd-service-running")).Notifies(riskFactorMrn("sshd-service")).WithImpact(&policy.Impact{Scoring: policy.ScoringSystem_IGNORE_SCORE, Action: policy.Action_IGNORE})
	rpTester.ReportingJobByMrn(riskFactorMrn("sshd-service")).WithType(policy.ReportingJob_RISK_FACTOR).Notifies(policyMrn("risk-factors-security"))

	rpTester.ReportingJobByMrn(queryMrn("query-1")).Notifies(policyMrn("testpolicy1"))
	rpTester.ReportingJobByMrn(queryMrn("query-2")).Notifies(policyMrn("testpolicy1"))

	rpTester.ReportingJobByMrn(policyMrn("testpolicy1")).Notifies("root")

	rpTester.doTest(t, rp)

	require.Equal(t, float32(0.9), rp.CollectorJob.RiskFactors[riskFactorMrn("sshd-service")].Magnitude.GetValue())
}

func TestResolveV2_RiskFactorsWithDataQueries(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
  - name: testpolicy1
    uid: testpolicy1
    groups:
    - filters: asset.name == "asset1"
      checks:
      - uid: query-1
        title: query-1
        mql: 3 == 3
      policies:
      - uid: risk-factors-security
  - uid: risk-factors-security
    name: Mondoo Risk Factors analysis
    version: "1.0.0"
    risk_factors:
      - uid: sshd-service
        title: SSHd Service running
        indicator: asset-in-use
        magnitude: 0.6
        filters:
          - mql: |
              asset.name == "asset1"
        checks:
          - uid: sshd-service-running
            mql: 1 == 1
        queries:
          - uid: sshd-service-info
            mql: asset.name
          - uid: static-number
            mql: return 42
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("testpolicy1")}},
	}, []*policy.Bundle{b})

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn:    "asset1",
		AssetFilters: []*policy.Mquery{{Mql: "asset.name == \"asset1\""}},
	})
	require.NoError(t, err)
	require.NotNil(t, rp)

	rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())

	rpTester.ExecutesQuery(queryMrn("query-1"))
	rpTester.ExecutesQuery(queryMrn("sshd-service-running"))
	rpTester.ExecutesQuery(queryMrn("sshd-service-info"))
	rpTester.ExecutesQuery(queryMrn("static-number"))

	rpTester.CodeIdReportingJobForMrn(queryMrn("sshd-service-running")).Notifies(riskFactorMrn("sshd-service")).WithImpact(&policy.Impact{Scoring: policy.ScoringSystem_IGNORE_SCORE, Action: policy.Action_IGNORE})
	// Data queries are not children of the risk factor reporting job — they produce data (not scores for detection) and are linked via RiskDataQueries instead.
	rpTester.ReportingJobByMrn(riskFactorMrn("sshd-service")).WithType(policy.ReportingJob_RISK_FACTOR).Notifies(policyMrn("risk-factors-security"))

	rpTester.doTest(t, rp)

	// Verify risk data queries are populated for the risk factor
	riskMrn := riskFactorMrn("sshd-service")
	require.Contains(t, rp.CollectorJob.RiskDataQueries, riskMrn)
	require.NotEmpty(t, rp.CollectorJob.RiskDataQueries[riskMrn].DatapointChecksums)
	// The key should be the query MRN
	require.Contains(t, rp.CollectorJob.RiskDataQueries[riskMrn].DatapointChecksums, queryMrn("sshd-service-info"))
	require.Contains(t, rp.CollectorJob.RiskDataQueries[riskMrn].DatapointChecksums, queryMrn("static-number"))
}

// TestResolveV2_RiskFactorDataInReport runs the full pipeline: resolve → execute
// MQL via mock runtime → collector stores results → GetReport enriches risk
// factor data. No manual StoreResults — the executor drives everything.
func TestResolveV2_RiskFactorDataInReport(t *testing.T) {
	ctx := context.Background()

	// The LinuxMock runtime has asset.name == "arch"
	runtime := testutils.LinuxMock()
	_, srv, err := inmemory.NewServices(runtime)
	require.NoError(t, err)

	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
  - name: testpolicy1
    uid: testpolicy1
    groups:
    - filters: asset.name == "asset1"
      checks:
      - uid: query-1
        title: query-1
        mql: 3 == 3
      policies:
      - uid: risk-factors-security
  - uid: risk-factors-security
    name: Mondoo Risk Factors analysis
    version: "1.0.0"
    risk_factors:
      - uid: sshd-service
        title: SSHd Service running
        indicator: asset-in-use
        magnitude: 0.6
        filters:
          - mql: |
              asset.name == "asset1"
        checks:
          - uid: sshd-service-running
            mql: 1 == 1
        queries:
          - uid: data-query-name
            mql: asset.name
          - uid: data-query-int
            mql: return 42
          - uid: data-query-title
            mql: asset.title
          - uid: data-query-family
            mql: asset.family
      - uid: platform-eol
        title: Platform approaching end of life
        indicator: asset-in-use
        magnitude: 0.4
        filters:
          - mql: |
              asset.name == "asset1"
        checks:
          - uid: platform-eol-check
            mql: 1 == 1
        queries:
          - uid: data-query-platform
            mql: asset.platform
          - uid: data-query-version
            mql: asset.version
          - uid: data-query-arch
            mql: asset.arch
`)

	_, err = srv.SetBundle(ctx, b)
	require.NoError(t, err)

	_, err = srv.Assign(ctx, &policy.PolicyAssignment{
		AssetMrn:   "asset1",
		PolicyMrns: []string{policyMrn("testpolicy1")},
	})
	require.NoError(t, err)

	assetFilters := []*policy.Mquery{{Mql: "asset.name == \"asset1\""}}

	rp, err := srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{
		AssetMrn:     "asset1",
		AssetFilters: assetFilters,
	})
	require.NoError(t, err)
	require.NotNil(t, rp)

	// Verify resolution produced the expected risk data query mappings for both risk factors
	sshdRiskMrn := riskFactorMrn("sshd-service")
	require.Contains(t, rp.CollectorJob.RiskDataQueries, sshdRiskMrn)
	sshdChecksums := rp.CollectorJob.RiskDataQueries[sshdRiskMrn].DatapointChecksums

	nameQueryMrn := queryMrn("data-query-name")
	require.Contains(t, sshdChecksums, nameQueryMrn)

	intQueryMrn := queryMrn("data-query-int")
	require.Contains(t, sshdChecksums, intQueryMrn)

	titleQueryMrn := queryMrn("data-query-title")
	require.Contains(t, sshdChecksums, titleQueryMrn)

	familyQueryMrn := queryMrn("data-query-family")
	require.Contains(t, sshdChecksums, familyQueryMrn)

	eolRiskMrn := riskFactorMrn("platform-eol")
	require.Contains(t, rp.CollectorJob.RiskDataQueries, eolRiskMrn)
	eolChecksums := rp.CollectorJob.RiskDataQueries[eolRiskMrn].DatapointChecksums

	platformQueryMrn := queryMrn("data-query-platform")
	require.Contains(t, eolChecksums, platformQueryMrn)

	versionQueryMrn := queryMrn("data-query-version")
	require.Contains(t, eolChecksums, versionQueryMrn)

	archQueryMrn := queryMrn("data-query-arch")
	require.Contains(t, eolChecksums, archQueryMrn)

	// Verify no cross-contamination between risk factors
	require.NotContains(t, sshdChecksums, platformQueryMrn)
	require.NotContains(t, sshdChecksums, versionQueryMrn)
	require.NotContains(t, eolChecksums, nameQueryMrn)
	require.NotContains(t, eolChecksums, intQueryMrn)

	// Execute: MQL runs against the mock runtime, BufferedCollector stores
	// data and risks via StoreResults automatically
	err = executor.ExecuteResolvedPolicy(ctx, runtime, srv, "asset1", rp, mql.DefaultFeatures, nil)
	require.NoError(t, err)

	// Wait for all scores to be computed
	_, err = policy.WaitUntilDone(srv, "asset1", "asset1", 1*time.Second)
	require.NoError(t, err)

	// GetReport enriches ScoredRiskFactor.Data from RiskDataQueries mappings
	report, err := srv.GetReport(ctx, &policy.EntityScoreReq{
		EntityMrn: "asset1",
		ScoreMrn:  "asset1",
	})
	require.NoError(t, err)
	require.NotNil(t, report)
	require.NotNil(t, report.Risks)

	// Verify the sshd-service risk factor data
	var foundSshd bool
	for _, risk := range report.Risks.Items {
		if risk.Mrn == sshdRiskMrn {
			foundSshd = true
			require.True(t, risk.IsDetected)
			require.NotNil(t, risk.Data)
			require.Len(t, risk.Data, 4)

			// asset.name returns "arch" from the LinuxMock recording
			require.Contains(t, risk.Data, nameQueryMrn)
			assert.Equal(t, "arch", string(risk.Data[nameQueryMrn].Data.Value))

			// return 42 produces a hardcoded int
			require.Contains(t, risk.Data, intQueryMrn)
			assert.Equal(t, llx.IntPrimitive(42).Type, risk.Data[intQueryMrn].Data.Type)
			assert.Equal(t, llx.IntPrimitive(42).Value, risk.Data[intQueryMrn].Data.Value)

			// asset.title returns the full title including kind
			require.Contains(t, risk.Data, titleQueryMrn)
			assert.Equal(t, "Arch Linux, Bare metal system", string(risk.Data[titleQueryMrn].Data.Value))

			// asset.family returns ["arch", "linux", "unix", "os"]
			require.Contains(t, risk.Data, familyQueryMrn)
			familyData := risk.Data[familyQueryMrn].Data
			require.NotNil(t, familyData)
			require.NotNil(t, familyData.Array)
			familyValues := make([]string, len(familyData.Array))
			for i, p := range familyData.Array {
				familyValues[i] = string(p.Value)
			}
			assert.Equal(t, []string{"arch", "linux", "unix", "os"}, familyValues)

			// sshd-service must NOT contain platform-eol's queries
			assert.NotContains(t, risk.Data, platformQueryMrn)
			assert.NotContains(t, risk.Data, versionQueryMrn)
			assert.NotContains(t, risk.Data, archQueryMrn)
			break
		}
	}
	require.True(t, foundSshd, "scored risk factor %s not found in report", sshdRiskMrn)

	// Verify the platform-eol risk factor data
	var foundEol bool
	for _, risk := range report.Risks.Items {
		if risk.Mrn == eolRiskMrn {
			foundEol = true
			require.True(t, risk.IsDetected)
			require.NotNil(t, risk.Data)
			require.Len(t, risk.Data, 3)

			require.Contains(t, risk.Data, platformQueryMrn)
			assert.Equal(t, "arch", string(risk.Data[platformQueryMrn].Data.Value))

			require.Contains(t, risk.Data, versionQueryMrn)
			assert.Equal(t, "rolling", string(risk.Data[versionQueryMrn].Data.Value))

			require.Contains(t, risk.Data, archQueryMrn)
			assert.Equal(t, "x86_64", string(risk.Data[archQueryMrn].Data.Value))

			// platform-eol must NOT contain sshd-service's queries
			assert.NotContains(t, risk.Data, nameQueryMrn)
			assert.NotContains(t, risk.Data, intQueryMrn)
			assert.NotContains(t, risk.Data, titleQueryMrn)
			assert.NotContains(t, risk.Data, familyQueryMrn)
			break
		}
	}
	require.True(t, foundEol, "scored risk factor %s not found in report", eolRiskMrn)
}

// TestResolveV2_CheckImpactOnPolicyEdge asserts that the check -> policy edge
// carries the check's severity. The banded score calculator derives a check's
// critical/high/medium/low band from the impact on that edge, so leaving it
// nil buckets every check as critical.
func TestResolveV2_CheckImpactOnPolicyEdge(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- owner_mrn: //test.sth
  mrn: //test.sth
  groups:
  - policies:
    - uid: policy1
- uid: policy1
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check-no-impact
    - uid: check-medium
    - uid: check-group-impact
      impact: 30
queries:
- uid: check-no-impact
  mql: true == true
- uid: check-medium
  mql: true == false
  impact: 60
- uid: check-group-impact
  mql: true == true
  impact: 80
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn:    "//test.sth",
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)
	require.NotNil(t, rp)

	rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
	// A check without any impact stays unbanded on the edge.
	rpTester.ReportingJobByMrn(queryMrn("check-no-impact")).Notifies(policyMrn("policy1")).WithImpact(nil)
	// The severity declared on the query itself reaches the policy edge.
	rpTester.ReportingJobByMrn(queryMrn("check-medium")).Notifies(policyMrn("policy1")).
		WithImpact(&policy.Impact{Value: &policy.ImpactValue{Value: 60}})
	// The worst impact wins, same as on the code id -> check edge.
	rpTester.ReportingJobByMrn(queryMrn("check-group-impact")).Notifies(policyMrn("policy1")).
		WithImpact(&policy.Impact{Value: &policy.ImpactValue{Value: 80}})

	rpTester.doTest(t, rp)
}

// A variant is not listed in any group, so the impact of its check has to be
// carried down to it. Without it the variant's own score rates every failure
// as critical.
func TestResolveV2_VariantCarriesCheckImpact(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - filters: "true"
    checks:
    - uid: check-medium
queries:
- uid: check-medium
  impact: 60
  variants:
  - uid: check-medium-variant
- uid: check-medium-variant
  filters: "true"
  mql: true == false
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn:    policyMrn("policy1"),
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)
	require.NotNil(t, rp)

	rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
	rpTester.CodeIdReportingJobForMrn(queryMrn("check-medium-variant")).Notifies(queryMrn("check-medium-variant")).
		WithImpact(&policy.Impact{Value: &policy.ImpactValue{Value: 60}})
	rpTester.ReportingJobByMrn(queryMrn("check-medium-variant")).Notifies(queryMrn("check-medium")).
		WithImpact(&policy.Impact{Value: &policy.ImpactValue{Value: 60}})
	rpTester.ReportingJobByMrn(queryMrn("check-medium")).Notifies("root").
		WithImpact(&policy.Impact{Value: &policy.ImpactValue{Value: 60}})

	rpTester.doTest(t, rp)
}

// TestResolveV2_BandedScoringUsesCheckImpact runs the full pipeline for a
// policy scored with BANDED. Each failing check has to land in the band that
// matches its own impact: a single failing MEDIUM check must not drag the
// policy score into the critical band.
func TestResolveV2_BandedScoringUsesCheckImpact(t *testing.T) {
	tests := []struct {
		name     string
		impact   int
		expected uint32
	}{
		// One failing check out of one, banded by its own severity:
		// crit -> floor(50*0), high -> floor(50*0)+10, mid -> floor(50*0)+30,
		// low -> floor(40*0)+60.
		{name: "critical", impact: 100, expected: 0},
		{name: "high", impact: 80, expected: 10},
		{name: "medium", impact: 60, expected: 30},
		{name: "low", impact: 20, expected: 60},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()

			runtime := testutils.LinuxMock()
			_, srv, err := inmemory.NewServices(runtime)
			require.NoError(t, err)

			b := parseBundle(t, `
owner_mrn: //test.sth
policies:
  - uid: banded-policy
    scoring_system: banded
    groups:
    - filters: asset.name == "asset1"
      checks:
      - uid: failing-check
        mql: 1 == 2
        impact: `+strconv.Itoa(test.impact)+`
`)

			_, err = srv.SetBundle(ctx, b)
			require.NoError(t, err)

			_, err = srv.Assign(ctx, &policy.PolicyAssignment{
				AssetMrn:   "asset1",
				PolicyMrns: []string{policyMrn("banded-policy")},
			})
			require.NoError(t, err)

			rp, err := srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{
				AssetMrn:     "asset1",
				AssetFilters: []*policy.Mquery{{Mql: "asset.name == \"asset1\""}},
			})
			require.NoError(t, err)
			require.NotNil(t, rp)

			err = executor.ExecuteResolvedPolicy(ctx, runtime, srv, "asset1", rp, mql.DefaultFeatures, nil)
			require.NoError(t, err)

			_, err = policy.WaitUntilDone(srv, "asset1", "asset1", 5*time.Second)
			require.NoError(t, err)

			report, err := srv.GetReport(ctx, &policy.EntityScoreReq{
				EntityMrn: "asset1",
				ScoreMrn:  "asset1",
			})
			require.NoError(t, err)
			require.NotNil(t, report)

			// The check itself is always floored at 100-impact, independent of
			// the policy's scoring system.
			checkScore := report.Scores[queryMrn("failing-check")]
			require.NotNil(t, checkScore, "check score not found in report")
			assert.Equal(t, uint32(100-test.impact), checkScore.Value, "check score")

			policyScore := report.Scores[policyMrn("banded-policy")]
			require.NotNil(t, policyScore, "policy score not found in report")
			assert.Equal(t, test.expected, policyScore.Value, "banded policy score")
		})
	}
}

func TestResolveV2_FrameworkExceptions(t *testing.T) {
	ctx := context.Background()
	bundleString := `
owner_mrn: //test.sth
policies:
- uid: ssh-policy
  name: SSH Policy
  groups:
  - filters: "true"
    checks:
    - uid: sshd-ciphers-01
      title: Prevent weaker CBC ciphers from being used
      mql: sshd.config.ciphers.none( /cbc/ )
      impact: 60
    - uid: sshd-ciphers-02
      title: Do not allow ciphers with few bits
      mql: sshd.config.ciphers.none( /128/ )
      impact: 60
    - uid: sshd-config-permissions
      title: SSH config editing should be limited to admins
      mql: sshd.config.file.permissions.mode == 0644
      impact: 100

frameworks:
- uid: mondoo-ucf
  name: Unified Compliance Framework
  groups:
  - title: System hardening
    controls:
    - uid: mondoo-ucf-01
      title: Only use strong ciphers
    - uid: mondoo-ucf-02
      title: Limit access to system configuration
    - uid: mondoo-ucf-03
      title: Only use ciphers with sufficient bits
  - title: exception-1
    type: 4
    controls:
    - uid: mondoo-ucf-02

framework_maps:
    - uid: compliance-to-ssh-policy
      mrn: //test.sth/framework/compliance-to-ssh-policy
      framework_owner:
        uid: mondoo-ucf
      policy_dependencies:
      - uid: ssh-policy
      controls:
      - uid: mondoo-ucf-01
        checks:
        - uid: sshd-ciphers-01
        - uid: sshd-ciphers-02
      - uid: mondoo-ucf-02
        checks:
        - uid: sshd-config-permissions
      - uid: mondoo-ucf-03
        checks:
        - uid: sshd-ciphers-02
`

	_, srv, err := inmemory.NewServices(providers.DefaultRuntime())
	require.NoError(t, err)

	t.Run("resolve with ignored control", func(t *testing.T) {
		b := parseBundle(t, bundleString)

		srv = initResolver(t, []*testAsset{
			{
				asset:      "asset1",
				policies:   []string{policyMrn("ssh-policy")},
				frameworks: []string{frameworkMrn("mondoo-ucf")},
			},
		}, []*policy.Bundle{b})

		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "asset1",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())

		rpTester.ReportingJobByMrn(controlMrn("mondoo-ucf-02")).Notifies(frameworkMrn("mondoo-ucf")).WithImpact(&policy.Impact{Scoring: policy.ScoringSystem_IGNORE_SCORE, Action: policy.Action_IGNORE})

		rpTester.doTest(t, rp)
	})

	t.Run("resolve with ignored control and validUntil", func(t *testing.T) {
		b := parseBundle(t, bundleString)
		b.Frameworks[0].Groups[1].EndDate = time.Now().Add(time.Hour).Unix()

		srv = initResolver(t, []*testAsset{
			{
				asset:      "asset1",
				policies:   []string{policyMrn("ssh-policy")},
				frameworks: []string{frameworkMrn("mondoo-ucf")},
			},
		}, []*policy.Bundle{b})

		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "asset1",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())

		rpTester.ReportingJobByMrn(controlMrn("mondoo-ucf-02")).Notifies(frameworkMrn("mondoo-ucf")).WithImpact(&policy.Impact{Scoring: policy.ScoringSystem_IGNORE_SCORE, Action: policy.Action_IGNORE})

		rpTester.doTest(t, rp)
	})

	t.Run("resolve with expired validUntil", func(t *testing.T) {
		b := parseBundle(t, bundleString)
		b.Frameworks[0].Groups[1].EndDate = time.Now().Add(-time.Hour).Unix()

		srv = initResolver(t, []*testAsset{
			{
				asset:      "asset1",
				policies:   []string{policyMrn("ssh-policy")},
				frameworks: []string{frameworkMrn("mondoo-ucf")},
			},
		}, []*policy.Bundle{b})

		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "asset1",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())

		rpTester.ReportingJobByMrn(controlMrn("mondoo-ucf-02")).Notifies(frameworkMrn("mondoo-ucf")).WithImpact(nil)

		rpTester.doTest(t, rp)
	})

	t.Run("resolve with expired validUntil", func(t *testing.T) {
		b := parseBundle(t, bundleString)
		b.Frameworks[0].Groups[1].EndDate = time.Now().Add(time.Hour).Unix()
		b.Frameworks[0].Groups[1].Type = policy.GroupType_DISABLE
		b.Frameworks[0].Groups[1].ReviewStatus = policy.ReviewStatus_REJECTED

		srv = initResolver(t, []*testAsset{
			{
				asset:      "asset1",
				policies:   []string{policyMrn("ssh-policy")},
				frameworks: []string{frameworkMrn("mondoo-ucf")},
			},
		}, []*policy.Bundle{b})

		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "asset1",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())

		rpTester.ReportingJobByMrn(controlMrn("mondoo-ucf-02")).Notifies(frameworkMrn("mondoo-ucf")).WithImpact(nil)

		rpTester.doTest(t, rp)
	})

	t.Run("resolve with disabled control", func(t *testing.T) {
		b := parseBundle(t, bundleString)
		b.Frameworks = append(b.Frameworks, &policy.Framework{
			Mrn: frameworkMrn("test"),
			Dependencies: []*policy.FrameworkRef{
				{
					Mrn:    frameworkMrn("mondoo-ucf"),
					Action: policy.Action_ACTIVATE,
				},
			},
			Groups: []*policy.FrameworkGroup{
				{
					Uid:  "test",
					Type: policy.GroupType_DISABLE,
					Controls: []*policy.Control{
						{Uid: b.Frameworks[0].Groups[0].Controls[0].Uid},
					},
				},
			},
		})

		srv = initResolver(t, []*testAsset{
			{
				asset:      "asset1",
				policies:   []string{policyMrn("ssh-policy")},
				frameworks: []string{frameworkMrn("mondoo-ucf"), frameworkMrn("test")},
			},
		}, []*policy.Bundle{b})

		rp, err := srv.Resolve(context.Background(), &policy.ResolveReq{
			PolicyMrn:    "asset1",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())

		rpTester.ReportingJobByMrn(controlMrn("mondoo-ucf-01")).DoesNotExist()

		rpTester.doTest(t, rp)
	})
}

func TestResolveV2_PolicyExceptionIgnored(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check1
      mql: asset.name == props.name
      props:
      - uid: name
        mql: return "definitely not the asset name"
    queries:
    - uid: query1
      mql: asset{*}
- owner_mrn: //test.sth
  mrn: //test.sth
  groups:
  - policies:
    - uid: policy1
  - type: ignored
    uid: "exceptions-1"
    checks:
    - uid: check1
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	t.Run("resolve with correct filters", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "//test.sth",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("query1"))
		rpTester.
			ExecutesQuery(queryMrn("check1")).
			WithProps(map[string]string{"name": `return "definitely not the asset name"`})
		rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies(queryMrn("check1"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("query1")).Notifies(queryMrn("query1"))
		rpTester.ReportingJobByMrn(queryMrn("check1")).Notifies(policyMrn("policy1")).WithImpact(&policy.Impact{Scoring: policy.ScoringSystem_IGNORE_SCORE, Action: policy.Action_IGNORE})
		rpTester.ReportingJobByMrn(queryMrn("query1")).Notifies(policyMrn("policy1"))
		rpTester.ReportingJobByMrn(policyMrn("policy1")).Notifies("root")

		rpTester.doTest(t, rp)
	})
}

// An exception can outlive the check it names, when the check is removed
// from its policy afterwards.
func TestResolveV2_PolicyExceptionOnRemovedCheck(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check1
      mql: 1 == 1
- owner_mrn: //test.sth
  mrn: //test.sth
  groups:
  - policies:
    - uid: policy1
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	withException := func(checkUID string) *policy.Policy {
		scope, err := srv.DataLake.GetRawPolicy(ctx, "//test.sth")
		require.NoError(t, err)
		scope = scope.CloneVT()
		scope.Groups = append(scope.Groups, &policy.PolicyGroup{
			Uid:    "exceptions-1",
			Type:   policy.GroupType_IGNORED,
			Checks: []*policy.Mquery{{Mrn: queryMrn(checkUID)}},
		})
		scope.InvalidateAllChecksums()
		return scope
	}
	updateChecksums := func(p *policy.Policy) error {
		_, err := p.UpdateChecksums(ctx, time.Now(),
			srv.DataLake.GetValidatedPolicy, srv.DataLake.GetQuery, nil, srv.NewCompilerConfig())
		return err
	}

	removed := withException("removed-check")
	require.NoError(t, updateChecksums(removed))
	require.NotEmpty(t, removed.GraphExecutionChecksum)

	existing := withException("check1")
	require.NoError(t, updateChecksums(existing))
	assert.NotEqual(t, existing.GraphExecutionChecksum, removed.GraphExecutionChecksum)

	// a check that is not an override entry must still exist
	scope := withException("removed-check")
	scope.Groups[len(scope.Groups)-1].Type = policy.GroupType_CHAPTER
	require.ErrorContains(t, updateChecksums(scope), "failed to get checksum for check")
}

func TestResolveV2_PolicyExceptionDisabled(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check1
      mql: asset.name == props.name
      props:
      - uid: name
        mql: return "definitely not the asset name"
    queries:
    - uid: query1
      mql: asset{*}
- owner_mrn: //test.sth
  mrn: //test.sth
  groups:
  - policies:
    - uid: policy1
  - type: disable
    uid: "exceptions-1"
    checks:
    - uid: query1
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	t.Run("resolve with correct filters", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    "//test.sth",
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.DoesNotExecutesQuery(queryMrn("query1"))
		rpTester.
			ExecutesQuery(queryMrn("check1")).
			WithProps(map[string]string{"name": `return "definitely not the asset name"`})
		rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies(queryMrn("check1"))
		rpTester.ReportingJobByMrn(queryMrn("check1")).Notifies(policyMrn("policy1"))
		rpTester.ReportingJobByMrn(policyMrn("policy1")).Notifies("root")

		rpTester.doTest(t, rp)
	})
}

func TestResolveV2_PropsDefinedAtPolicy(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  props:
  - uid: name
    mql: return "definitely not the asset name"
    for:
    - uid: name
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check1
      mql: asset.name == props.name
      props:
      - uid: name
    queries:
    - uid: query1
      mql: asset{*}
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	t.Run("resolve with correct filters", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    policyMrn("policy1"),
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)
		require.Len(t, rp.ExecutionJob.Queries, 3)
		require.Len(t, rp.Filters, 1)
		require.Len(t, rp.CollectorJob.ReportingJobs, 5)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("query1"))
		rpTester.
			ExecutesQuery(queryMrn("check1")).
			WithProps(map[string]string{"name": `return "definitely not the asset name"`})
		rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies(queryMrn("check1"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("query1")).Notifies(queryMrn("query1"))
		rpTester.ReportingJobByMrn(queryMrn("check1")).Notifies("root")
		rpTester.ReportingJobByMrn(queryMrn("query1")).Notifies("root")

		rpTester.doTest(t, rp)
	})
}

func TestResolveV2_ImplicitProps(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  props:
  - uid: name
    mql: return "definitely not the asset name"
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check1
      mql: asset.name == props.name
    queries:
    - uid: query1
      mql: asset{*}
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	t.Run("resolve with correct filters", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    policyMrn("policy1"),
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)
		require.Len(t, rp.ExecutionJob.Queries, 3)
		require.Len(t, rp.Filters, 1)
		require.Len(t, rp.CollectorJob.ReportingJobs, 5)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("query1"))
		rpTester.
			ExecutesQuery(queryMrn("check1")).
			WithProps(map[string]string{"name": `return "definitely not the asset name"`})
		rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies(queryMrn("check1"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("query1")).Notifies(queryMrn("query1"))
		rpTester.ReportingJobByMrn(queryMrn("check1")).Notifies("root")
		rpTester.ReportingJobByMrn(queryMrn("query1")).Notifies("root")

		rpTester.doTest(t, rp)
	})
}

// A check that is defined in the bundle's shared `queries` section and only
// referenced by uid from a group is compiled on a merged copy of the query.
// Implicit properties resolved during that compilation have to make it back
// into the shared query, otherwise resolving fails with "cannot find property".
func TestResolveV2_ImplicitProps_SharedQuery(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  props:
  - uid: name
    mql: return "definitely not the asset name"
  groups:
  - type: chapter
    filters: "true"
    checks:
    - uid: check1
queries:
- uid: check1
  mql: asset.name == props.name
`)

	srv := initResolver(t, []*testAsset{
		{asset: "asset1", policies: []string{policyMrn("policy1")}},
	}, []*policy.Bundle{b})

	t.Run("resolve with correct filters", func(t *testing.T) {
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    policyMrn("policy1"),
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.
			ExecutesQuery(queryMrn("check1")).
			WithProps(map[string]string{"name": `return "definitely not the asset name"`})
		rpTester.CodeIdReportingJobForMrn(queryMrn("check1")).Notifies(queryMrn("check1"))
		rpTester.ReportingJobByMrn(queryMrn("check1")).Notifies("root")

		rpTester.doTest(t, rp)
	})
}

func TestResolveV2_ValidUntil(t *testing.T) {
	ctx := context.Background()
	bYaml := `
owner_mrn: //test.sth
policies:
  - uid: example1
    name: Example policy 1
    groups:
      - filters:
          - mql: "true"
        checks:
          - uid: check-01
            mql: |
              1 == 2
            impact: 95

      - type: override
        title: Exception 1
        valid:
          until: 2025-09-01
        checks:
          - uid: check-01
            action: preview
`

	t.Run("now is before validUntil", func(t *testing.T) {
		b := parseBundle(t, bYaml)
		srv := initResolver(t, []*testAsset{
			{asset: "asset1", policies: []string{policyMrn("example1")}},
		}, []*policy.Bundle{b})
		srv.NowProvider = func() time.Time {
			return time.Date(2024, 9, 1, 0, 0, 0, 0, time.UTC)
		}
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    policyMrn("example1"),
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("check-01"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("check-01")).
			Notifies(queryMrn("check-01")).
			WithImpact(&policy.Impact{Scoring: policy.ScoringSystem_IGNORE_SCORE, Action: policy.Action_IGNORE, Value: &policy.ImpactValue{Value: 95}})
		rpTester.ReportingJobByMrn(queryMrn("check-01")).Notifies("root")
		rpTester.doTest(t, rp)
	})

	t.Run("now is after validUntil", func(t *testing.T) {
		b := parseBundle(t, bYaml)
		srv := initResolver(t, []*testAsset{
			{asset: "asset1", policies: []string{policyMrn("example1")}},
		}, []*policy.Bundle{b})
		srv.NowProvider = func() time.Time {
			return time.Date(2025, 9, 2, 0, 0, 0, 0, time.UTC)
		}
		rp, err := srv.Resolve(ctx, &policy.ResolveReq{
			PolicyMrn:    policyMrn("example1"),
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		require.NoError(t, err)
		require.NotNil(t, rp)

		rpTester := newResolvedPolicyTester(b, srv.NewCompilerConfig())
		rpTester.ExecutesQuery(queryMrn("check-01"))
		rpTester.CodeIdReportingJobForMrn(queryMrn("check-01")).
			Notifies(queryMrn("check-01")).
			WithImpact(&policy.Impact{Value: &policy.ImpactValue{Value: 95}})
		rpTester.ReportingJobByMrn(queryMrn("check-01")).Notifies("root")
		rpTester.doTest(t, rp)
	})
}

// uncompilableCheckMql fails to compile: `\(` is not a valid escape sequence in
// a double-quoted MQL string. Older parsers accepted it, so content written for
// them can still be stored with a code id even though it no longer compiles.
const uncompilableCheckMql = `files.find(from: "/etc/ssl", regex: "\(.*\.crt\)\|\(.*\.pem\)").list.length >= 0`

// setupUncompilableCheck stores a policy with one valid check and one check
// whose stored MQL no longer compiles, and assigns it to the given asset. The
// bundle is compiled while both checks are valid and the MQL is swapped
// afterwards, which is what a stored bundle looks like once the compiler has
// become stricter than the one it was compiled with.
func setupUncompilableCheck(t *testing.T, assetMrns ...string) (*policy.LocalServices, llx.Runtime, *policy.PolicyBundleMap) {
	ctx := context.Background()
	runtime := testutils.LinuxMock()
	_, srv, err := inmemory.NewServices(runtime)
	require.NoError(t, err)

	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - filters: "true"
    checks:
    - uid: check-good
      mql: 1 == 1
    - uid: check-bad
      mql: 2 == 2
`)
	bundleMap, err := b.Compile(ctx, runtime.Schema(), nil)
	require.NoError(t, err)
	bundleMap.Queries[queryMrn("check-bad")].Mql = uncompilableCheckMql
	_, err = bundleMap.Queries[queryMrn("check-bad")].Compile(nil, srv.NewCompilerConfig())
	require.ErrorContains(t, err, "invalid escape sequence")

	require.NoError(t, srv.SetBundleMap(ctx, bundleMap))
	for _, assetMrn := range assetMrns {
		_, err = srv.Assign(ctx, &policy.PolicyAssignment{
			AssetMrn:   assetMrn,
			PolicyMrns: []string{policyMrn("policy1")},
		})
		require.NoError(t, err)
	}
	return srv, runtime, bundleMap
}

func TestResolveV2_UncompilableCheck(t *testing.T) {
	ctx := context.Background()
	srv, runtime, bundleMap := setupUncompilableCheck(t, "asset1")

	rp, err := srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{
		AssetMrn:     "asset1",
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err, "one uncompilable check must not fail the whole resolve")
	require.NotNil(t, rp)

	goodQuery := rp.ExecutionJob.Queries[bundleMap.Queries[queryMrn("check-good")].CodeId]
	require.NotNil(t, goodQuery)
	assert.Empty(t, goodQuery.CompileError)

	badCodeId := bundleMap.Queries[queryMrn("check-bad")].CodeId
	badQuery := rp.ExecutionJob.Queries[badCodeId]
	require.NotNil(t, badQuery, "the uncompilable check must stay in the execution job")
	assert.Contains(t, badQuery.CompileError, "invalid escape sequence")
	assert.Equal(t, badCodeId, badQuery.Code.CodeV2.Id)

	err = executor.ExecuteResolvedPolicy(ctx, runtime, srv, "asset1", rp, mql.DefaultFeatures, nil)
	require.NoError(t, err)
	_, err = policy.WaitUntilDone(srv, "asset1", "asset1", 1*time.Second)
	require.NoError(t, err)

	report, err := srv.GetReport(ctx, &policy.EntityScoreReq{EntityMrn: "asset1", ScoreMrn: "asset1"})
	require.NoError(t, err)

	good := report.Scores[queryMrn("check-good")]
	require.NotNil(t, good)
	assert.Equal(t, policy.ScoreType_Result, good.Type)
	assert.Equal(t, uint32(100), good.Value)

	bad := report.Scores[queryMrn("check-bad")]
	require.NotNil(t, bad, "the uncompilable check must still be scored")
	assert.Equal(t, policy.ScoreType_Error, bad.Type)
	assert.Contains(t, bad.Message, "invalid escape sequence")
}

// TestResolveV2_UncompilableCheck_OldClient runs the resolved policy the way a
// client that predates ExecutionQuery.CompileError would: it ignores the field
// and runs the stand-in code. The scan must finish, and the check is skipped.
func TestResolveV2_UncompilableCheck_OldClient(t *testing.T) {
	ctx := context.Background()
	srv, runtime, _ := setupUncompilableCheck(t, "asset1")

	rp, err := srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{
		AssetMrn:     "asset1",
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)

	rp = rp.CloneVT()
	for _, eq := range rp.ExecutionJob.Queries {
		eq.CompileError = ""
	}

	err = executor.ExecuteResolvedPolicy(ctx, runtime, srv, "asset1", rp, mql.DefaultFeatures, nil)
	require.NoError(t, err)
	_, err = policy.WaitUntilDone(srv, "asset1", "asset1", 1*time.Second)
	require.NoError(t, err)

	report, err := srv.GetReport(ctx, &policy.EntityScoreReq{EntityMrn: "asset1", ScoreMrn: "asset1"})
	require.NoError(t, err)

	good := report.Scores[queryMrn("check-good")]
	require.NotNil(t, good)
	assert.Equal(t, policy.ScoreType_Result, good.Type)
	assert.Equal(t, uint32(100), good.Value)

	bad := report.Scores[queryMrn("check-bad")]
	require.NotNil(t, bad)
	assert.Equal(t, policy.ScoreType_Skip, bad.Type)
}

const uncompilablePropertyMql = `return "\(.*\.crt\)"`

// The bundle is compiled while valid; the property's MQL is swapped afterwards.
func setupUncompilableProperty(t *testing.T, assetMrns ...string) (*policy.LocalServices, llx.Runtime, *policy.PolicyBundleMap) {
	ctx := context.Background()
	runtime := testutils.LinuxMock()
	_, srv, err := inmemory.NewServices(runtime)
	require.NoError(t, err)

	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - filters: "true"
    checks:
    - uid: check-good
      mql: 1 == 1
    - uid: check-bad
      mql: props.pattern == "x"
      props:
      - uid: pattern
        mql: return "x"
`)
	bundleMap, err := b.Compile(ctx, runtime.Schema(), nil)
	require.NoError(t, err)

	props := bundleMap.Queries[queryMrn("check-bad")].Props
	require.Len(t, props, 1)
	props[0].Mql = uncompilablePropertyMql
	_, err = props[0].Compile(nil, srv.NewCompilerConfig())
	require.ErrorContains(t, err, "invalid escape sequence")

	require.NoError(t, srv.SetBundleMap(ctx, bundleMap),
		"a stored property that no longer compiles must not fail the checksums of the policy")
	for _, assetMrn := range assetMrns {
		_, err = srv.Assign(ctx, &policy.PolicyAssignment{
			AssetMrn:   assetMrn,
			PolicyMrns: []string{policyMrn("policy1")},
		})
		require.NoError(t, err)
	}
	return srv, runtime, bundleMap
}

func TestResolveV2_UncompilableProperty(t *testing.T) {
	ctx := context.Background()
	srv, runtime, bundleMap := setupUncompilableProperty(t, "asset1")

	rp, err := srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{
		AssetMrn:     "asset1",
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err, "one uncompilable property must not fail the whole resolve")
	require.NotNil(t, rp)

	goodQuery := rp.ExecutionJob.Queries[bundleMap.Queries[queryMrn("check-good")].CodeId]
	require.NotNil(t, goodQuery)
	assert.Empty(t, goodQuery.CompileError)

	badQuery := rp.ExecutionJob.Queries[bundleMap.Queries[queryMrn("check-bad")].CodeId]
	require.NotNil(t, badQuery, "the check with the uncompilable property must stay in the execution job")
	assert.Contains(t, badQuery.CompileError, "invalid escape sequence")

	err = executor.ExecuteResolvedPolicy(ctx, runtime, srv, "asset1", rp, mql.DefaultFeatures, nil)
	require.NoError(t, err)
	_, err = policy.WaitUntilDone(srv, "asset1", "asset1", 1*time.Second)
	require.NoError(t, err)

	report, err := srv.GetReport(ctx, &policy.EntityScoreReq{EntityMrn: "asset1", ScoreMrn: "asset1"})
	require.NoError(t, err)

	good := report.Scores[queryMrn("check-good")]
	require.NotNil(t, good)
	assert.Equal(t, policy.ScoreType_Result, good.Type)
	assert.Equal(t, uint32(100), good.Value)

	bad := report.Scores[queryMrn("check-bad")]
	require.NotNil(t, bad, "the check with the uncompilable property must still be scored")
	assert.Equal(t, policy.ScoreType_Error, bad.Type)
	assert.Contains(t, bad.Message, "invalid escape sequence")
}

func TestUncompilableProperty_Checksum(t *testing.T) {
	ctx := context.Background()
	conf := mqlc.NewConfig(testutils.LinuxMock().Schema(), mql.DefaultFeatures)

	newQuery := func() *policy.Mquery {
		return &policy.Mquery{
			Mrn:    queryMrn("check"),
			Mql:    `props.pattern == "x"`,
			CodeId: "code-id",
			Props: []*policy.Property{{
				Mrn:    queryMrn("check") + "/props/pattern",
				Mql:    `return "x"`,
				CodeId: "stored-code-id",
				Type:   string(types.String),
			}},
		}
	}

	compiles := newQuery()
	require.NoError(t, compiles.RefreshChecksum(ctx, conf, nil))

	broken := newQuery()
	broken.Props[0].Mql = uncompilablePropertyMql
	require.NoError(t, broken.RefreshChecksum(ctx, conf, nil))
	assert.NotEmpty(t, broken.Checksum)
	assert.Equal(t, "stored-code-id", broken.Props[0].CodeId, "the property keeps what it was stored with")

	assert.NotEqual(t, compiles.Checksum, broken.Checksum)

	// only a compile failure is tolerated
	empty := newQuery()
	empty.Props[0].Mql = ""
	empty.Props[0].Type = ""
	require.Error(t, empty.RefreshChecksum(ctx, conf, nil))
}

func TestUncompilableProperty_UploadRefused(t *testing.T) {
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy1
  groups:
  - filters: "true"
    checks:
    - uid: check-bad
      mql: props.pattern == "x"
      props:
      - uid: pattern
        mql: return "\(.*\.crt\)"
`)
	_, err := b.Compile(context.Background(), testutils.LinuxMock().Schema(), nil)
	require.ErrorContains(t, err, "failed to compile property")
	require.ErrorContains(t, err, "invalid escape sequence")
}

// Policies can share policies and list one twice. The work grows with the number
// of policies, not with the number of ways to reach one.
func TestResolveV2_SharedPolicies(t *testing.T) {
	const depth = 40
	doc := "owner_mrn: //test.sth\npolicies:\n"
	for i := range depth {
		doc += fmt.Sprintf("  - {uid: policy%d, groups: [{type: chapter, policies: [{uid: policy%d}, {uid: policy%d}]}]}\n", i, i+1, i+1)
	}
	doc += fmt.Sprintf("  - {uid: policy%d, groups: [{type: chapter, filters: 'true', checks: [{uid: check, mql: 1 == 1}]}]}\n", depth)

	done := make(chan struct{})
	go func() {
		defer close(done)
		b := parseBundle(t, doc)
		srv := initResolver(t, []*testAsset{{asset: "asset1", policies: []string{policyMrn("policy0")}}}, []*policy.Bundle{b})
		rp, err := srv.Resolve(context.Background(), &policy.ResolveReq{
			PolicyMrn:    policyMrn("policy0"),
			AssetFilters: []*policy.Mquery{{Mql: "true"}},
		})
		if assert.NoError(t, err) {
			assert.Len(t, rp.ExecutionJob.Queries, 1)
		}
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("resolving does not end")
	}
}

// When a shared policy and another one set the same thing, the last of all the
// places wins, also when the shared policy is listed before the other one too.
func TestResolveV2_SharedPolicyOverrides(t *testing.T) {
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
  - uid: root
    groups:
      - type: chapter
        policies: [{uid: base}, {uid: first}, {uid: second}, {uid: user}] # in the order of their names
  - uid: user
    groups:
      - type: chapter
        policies: [{uid: first}]
  - uid: base
    groups:
      - filters: "true"
        checks: [{uid: check, mql: 1 == 1}]
  - uid: first
    groups:
      - type: override
        filters: "true"
        checks: [{uid: check, action: modify, mql: 1 == 2}]
  - uid: second
    groups:
      - type: override
        filters: "true"
        checks: [{uid: check, action: modify, mql: 1 == 3}]
`)
	srv := initResolver(t, []*testAsset{{asset: "asset1", policies: []string{policyMrn("root")}}}, []*policy.Bundle{b})
	rp, err := srv.Resolve(context.Background(), &policy.ResolveReq{
		PolicyMrn:    policyMrn("root"),
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)
	require.Len(t, rp.ExecutionJob.Queries, 1)
	for _, q := range rp.ExecutionJob.Queries {
		assert.Equal(t, "1 == 2", q.Query)
	}
}

func TestResolveV2_ValidFrom(t *testing.T) {
	start := time.Date(2025, 9, 1, 0, 0, 0, 0, time.UTC)
	doc := `
owner_mrn: //test.sth
policies:
  - uid: example1
    groups:
      - filters: "true"
        checks: [{uid: always, mql: 1 == 1}]
      - filters: "true"
        checks: [{uid: later, mql: 1 == 2}]
`
	for name, setStart := range map[string]func(g *policy.PolicyGroup){
		"valid from": func(g *policy.PolicyGroup) {
			g.Valid = &policy.Validity{From: &policy.HumanTime{Seconds: start.Unix()}}
		},
		"start date": func(g *policy.PolicyGroup) { g.StartDate = start.Unix() },
	} {
		t.Run(name, func(t *testing.T) {
			for now, queries := range map[time.Time]int{start.Add(-time.Hour): 1, start: 2, start.Add(time.Hour): 2} {
				b := parseBundle(t, doc)
				setStart(b.Policies[0].Groups[1])
				srv := initResolver(t, []*testAsset{{asset: "asset1", policies: []string{policyMrn("example1")}}}, []*policy.Bundle{b})
				srv.NowProvider = func() time.Time { return now }
				rp, err := srv.Resolve(context.Background(), &policy.ResolveReq{
					PolicyMrn:    policyMrn("example1"),
					AssetFilters: []*policy.Mquery{{Mql: "true"}},
				})
				require.NoError(t, err)
				assert.Len(t, rp.ExecutionJob.Queries, queries, "at %s", now)
			}
		})
	}
}
