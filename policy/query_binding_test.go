// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/datalakes/inmemory"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/executor"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

// Every check reads [3, 5].all(_ <= props.limit), so all of them have one code
// id. Limits of 4 fail, limits of 10 pass.
const sameQueryOtherProps = `
owner_mrn: //test.sth
policies:
- uid: space
  groups:
  - policies:
    - uid: policy-one
    - uid: policy-two
    - uid: overridden
- uid: policy-one
  groups:
  - filters: "true"
    checks:
    - uid: a-loose
    - uid: b-strict
    - uid: c-loose-too
- uid: policy-two
  groups:
  - filters: "true"
    checks:
    - uid: d-strict
- uid: overridden
  props:
  - uid: site-limit
    mql: return 4
    for:
    - uid: limit
  groups:
  - filters: "true"
    checks:
    - uid: e-made-strict
      mql: "[3, 5].all(_ <= props.limit)"
      props:
      - uid: limit
        mql: return 10
queries:
- uid: a-loose
  mql: "[3, 5].all(_ <= props.limit)"
  props:
  - uid: limit
    mql: return 10
- uid: b-strict
  mql: "[3, 5].all(_ <= props.limit)"
  props:
  - uid: limit
    mql: return 4
- uid: c-loose-too
  mql: "[3, 5].all(_ <= props.limit)"
  props:
  - uid: limit
    mql: return 10
- uid: d-strict
  mql: "[3, 5].all(_ <= props.limit)"
  props:
  - uid: limit
    mql: return 4
frameworks:
- uid: framework
  name: framework
  groups:
  - title: group
    controls:
    - uid: control-loose
      title: loose
    - uid: control-strict
      title: strict
    - uid: control-both
      title: both
framework_maps:
- uid: framework-map
  framework_owner:
    uid: framework
  policy_dependencies:
  - uid: policy-one
  controls:
  - uid: control-loose
    checks:
    - uid: a-loose
    - uid: c-loose-too
  - uid: control-strict
    checks:
    - uid: b-strict
  - uid: control-both
    checks:
    - uid: a-loose
    - uid: b-strict
`

func resolveSameQueryOtherProps(t *testing.T) (*policy.ResolvedPolicy, *policy.Report, map[string]*policy.Mquery) {
	t.Helper()
	ctx := context.Background()
	runtime := testutils.LinuxMock()
	_, srv, err := inmemory.NewServices(runtime)
	require.NoError(t, err)

	_, err = srv.SetBundle(ctx, parseBundle(t, sameQueryOtherProps))
	require.NoError(t, err)
	_, err = srv.Assign(ctx, &policy.PolicyAssignment{
		AssetMrn:      "asset1",
		PolicyMrns:    []string{policyMrn("space")},
		FrameworkMrns: []string{frameworkMrn("framework")},
	})
	require.NoError(t, err)

	rp, err := srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{
		AssetMrn:     "asset1",
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)

	require.NoError(t, executor.ExecuteResolvedPolicy(ctx, runtime, srv, "asset1", rp, mql.DefaultFeatures, nil))
	_, err = policy.WaitUntilDone(srv, "asset1", "asset1", 5*time.Second)
	require.NoError(t, err)
	report, err := srv.GetReport(ctx, &policy.EntityScoreReq{EntityMrn: "asset1", ScoreMrn: "asset1"})
	require.NoError(t, err)

	bundle, err := srv.GetBundle(ctx, &policy.Mrn{Mrn: "asset1"})
	require.NoError(t, err)
	return rp, report, bundle.ToMap().Queries
}

func TestSameQueryWithOtherPropsHasItsOwnResult(t *testing.T) {
	rp, report, queries := resolveSameQueryOtherProps(t)

	expected := map[string]uint32{
		queryMrn("a-loose"):          100,
		queryMrn("b-strict"):         0,
		queryMrn("c-loose-too"):      100,
		queryMrn("d-strict"):         0,
		queryMrn("e-made-strict"):    0,
		controlMrn("control-loose"):  100,
		controlMrn("control-strict"): 0,
	}
	for mrn, value := range expected {
		score := report.Scores[mrn]
		if assert.NotNil(t, score, mrn) {
			assert.Equal(t, policy.ScoreType_Result, score.Type, mrn)
			assert.Equal(t, value, score.Value, mrn)
		}
	}
	both := report.Scores[controlMrn("control-both")]
	require.NotNil(t, both)
	assert.Less(t, both.Value, uint32(100))

	// The assertion a report prints is the one of the check's own limit.
	for uid, success := range map[string]bool{"a-loose": true, "b-strict": false, "c-loose-too": true, "d-strict": false} {
		code := rp.GetCodeBundle(queries[queryMrn(uid)])
		require.NotNil(t, code, uid)
		assessment := policy.Query2Assessment(code, report)
		require.NotNil(t, assessment, uid)
		assert.Equal(t, success, assessment.Success, uid)
	}
}

func TestSameQueryWithOtherPropsCodeIds(t *testing.T) {
	rp, _, queries := resolveSameQueryOtherProps(t)
	id := func(uid string) string { return rp.ExecutedCodeID(queries[queryMrn(uid)]) }

	codeID := queries[queryMrn("a-loose")].CodeId
	require.Equal(t, codeID, queries[queryMrn("b-strict")].CodeId, "the test needs checks that share a code id")

	// The first check by MRN keeps the code id, and equal values run once.
	assert.Equal(t, codeID, id("a-loose"))
	assert.Equal(t, codeID, id("c-loose-too"))
	assert.NotEqual(t, codeID, id("b-strict"))
	assert.Equal(t, id("b-strict"), id("d-strict"))
	assert.Equal(t, id("b-strict"), id("e-made-strict"))

	// two limits, two runs of the check
	require.Len(t, rp.ExecutionJob.Queries, 4)
	loose, strict := rp.ExecutionJob.Queries[codeID], rp.ExecutionJob.Queries[id("b-strict")]
	assert.Equal(t, id("b-strict"), strict.Code.CodeV2.Id)
	for _, checksum := range strict.Datapoints {
		assert.NotContains(t, loose.Datapoints, checksum)
		assert.Contains(t, rp.CollectorJob.Datapoints, checksum)
	}

	// The ids do not depend on the order in which maps are read.
	for range 5 {
		again, _, _ := resolveSameQueryOtherProps(t)
		assert.Equal(t, rp.ExecutionJob.Checksum, again.ExecutionJob.Checksum)
		assert.Equal(t, rp.CollectorJob.Checksum, again.CollectorJob.Checksum)
		assert.Equal(t, id("b-strict"), again.ExecutedCodeID(queries[queryMrn("b-strict")]))
	}
}
