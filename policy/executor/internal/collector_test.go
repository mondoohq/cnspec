// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package internal

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/types"
	"google.golang.org/protobuf/proto"
)

// storingResolver records the results it is asked to store. Setting bucket
// makes it report that results go to the bucket with the scan data store.
type storingResolver struct {
	policy.PolicyResolver
	bucket bool
	stored map[string]bool
}

func (r *storingResolver) UploadsResultsToBucket() bool { return r.bucket }

func (r *storingResolver) StoreResults(_ context.Context, req *policy.StoreResultsReq) (*policy.Empty, error) {
	for id := range req.Data {
		r.stored[id] = true
	}
	return &policy.Empty{}, nil
}

// blockResult is a list of blocks of roughly the given size, the shape of a
// `list { fields }` query result.
func blockResult(codeID string, mb int) *llx.RawResult {
	items := make([]any, 0, mb*100)
	for range mb * 100 {
		items = append(items, map[string]any{"field": llx.StringData(strings.Repeat("a", 10000))})
	}
	return &llx.RawResult{CodeID: codeID, Data: &llx.RawData{Type: types.Array(types.Block), Value: items}}
}

func TestPolicyServiceCollectorResultSizeLimit(t *testing.T) {
	results := []*llx.RawResult{
		blockResult("small", 1),
		blockResult("10mb", 10),
		blockResult("25mb", 25),
	}

	t.Run("sent upstream: 6 MB request limit", func(t *testing.T) {
		r := &storingResolver{stored: map[string]bool{}}
		NewPolicyServiceCollector("asset", r).Sink(context.Background(), results, nil, nil, true)
		assert.Equal(t, map[string]bool{"small": true}, r.stored)
	})

	t.Run("uploaded to the bucket: 20 MB limit", func(t *testing.T) {
		r := &storingResolver{bucket: true, stored: map[string]bool{}}
		NewPolicyServiceCollector("asset", r).Sink(context.Background(), results, nil, nil, true)
		assert.Equal(t, map[string]bool{"small": true, "10mb": true}, r.stored)
	})
}

func TestListScoredRisksReportsErroredFactors(t *testing.T) {
	c := &BufferedCollector{riskMRNs: map[string][]string{
		"check-a": {"//risk/samba"},
		"check-b": {"//risk/samba"},
		"check-c": {"//risk/ldap"},
		"check-d": {"//risk/mssql"},
		"check-e": {"//risk/postgres"},
		"check-f": {"//risk/postgres"},
	}}
	risks := map[string]riskOutcome{}
	consume := func(qrID string, score *policy.Score) {
		score.QrId = qrID
		assert.True(t, c.consumeRisk(score, risks))
	}
	errored := &policy.Score{Type: policy.ScoreType_Error, Value: 0, ScoreCompletion: 100}
	failed := &policy.Score{Type: policy.ScoreType_Result, Value: 0, ScoreCompletion: 100}
	passed := &policy.Score{Type: policy.ScoreType_Result, Value: 100, ScoreCompletion: 100}

	// samba: one check errored, another detected it. A detection is an answer.
	consume("check-a", proto.Clone(errored).(*policy.Score))
	consume("check-b", proto.Clone(passed).(*policy.Score))
	// ldap: its only check errored.
	consume("check-c", proto.Clone(errored).(*policy.Score))
	// mssql: its only check ran and did not detect it.
	consume("check-d", proto.Clone(failed).(*policy.Score))
	// postgres: one check did not detect it and another errored, so the
	// errored one might have.
	consume("check-e", proto.Clone(failed).(*policy.Score))
	consume("check-f", proto.Clone(errored).(*policy.Score))
	assert.False(t, c.consumeRisk(&policy.Score{QrId: "not-a-risk-check"}, risks))

	got := map[string]*policy.ScoredRiskFactor{}
	for _, r := range listScoredRisks(risks) {
		got[r.Mrn] = r
	}
	assert.Len(t, got, 4)
	assert.True(t, got["//risk/samba"].IsDetected)
	assert.False(t, got["//risk/samba"].IsErrored)
	// An errored factor stays not detected, so a server without the flag
	// reads it as clients before it reported.
	assert.False(t, got["//risk/ldap"].IsDetected)
	assert.True(t, got["//risk/ldap"].IsErrored)
	assert.False(t, got["//risk/mssql"].IsDetected)
	assert.False(t, got["//risk/mssql"].IsErrored)
	assert.False(t, got["//risk/postgres"].IsDetected)
	assert.True(t, got["//risk/postgres"].IsErrored)
}
