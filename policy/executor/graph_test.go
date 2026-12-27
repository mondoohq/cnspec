// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package executor

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/datalakes/inmemory"
	"go.mondoo.com/cnspec/policy"
	mql "go.mondoo.com/mql"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

func filterScore(qrID string, value uint32) *policy.Score {
	return &policy.Score{
		QrId:            qrID,
		Type:            policy.ScoreType_Result,
		Value:           value,
		ScoreCompletion: 100,
	}
}

// The graph emits a score every round a query's entrypoints are all resolved,
// and a provisional round can score 100 on a filter that does not actually
// match (a shared entrypoint checksum resolved by another query as a
// short-circuit nil, which score() skips instead of failing). Only the final
// score may decide whether the filter matched.
func TestFilterScoreTracker_ProvisionalPassIsRevised(t *testing.T) {
	// The Debian 8 filter on a Debian 11 host: `asset.platform == "debian"`
	// and `asset.kind != "container-image"` resolve TRUE from the Debian 9/10
	// filters (identical statements, identical checksums) while
	// `asset.version == /^8\./` is still nil, so the query provisionally
	// scores 100. Once its own execution reports the version statement as
	// false, the node recalculates to 0.
	tracker := newFilterScoreTracker()
	tracker.record(filterScore("debian8-filter", 100))
	tracker.record(filterScore("debian8-filter", 0))

	assert.NotContains(t, tracker.passing(), "debian8-filter",
		"a provisional 100 that was revised to 0 must not count as a match")
}

func TestFilterScoreTracker_Passing(t *testing.T) {
	t.Run("a single passing score matches", func(t *testing.T) {
		tracker := newFilterScoreTracker()
		tracker.record(filterScore("debian11-filter", 100))
		assert.Contains(t, tracker.passing(), "debian11-filter")
	})

	t.Run("a provisional failure upgraded to a pass matches", func(t *testing.T) {
		// The mirror of the case above: a placeholder from a query that could
		// not run poisons a shared checksum first, and the query's own
		// execution then reports the real, passing result.
		tracker := newFilterScoreTracker()
		tracker.record(filterScore("debian11-filter", 0))
		tracker.record(filterScore("debian11-filter", 100))
		assert.Contains(t, tracker.passing(), "debian11-filter")
	})

	t.Run("a failing score does not match", func(t *testing.T) {
		tracker := newFilterScoreTracker()
		tracker.record(filterScore("debian8-filter", 0))
		assert.Empty(t, tracker.passing())
	})

	t.Run("an incomplete score does not match", func(t *testing.T) {
		tracker := newFilterScoreTracker()
		s := filterScore("debian8-filter", 100)
		s.ScoreCompletion = 50
		tracker.record(s)
		assert.Empty(t, tracker.passing())
	})

	t.Run("an errored score does not match", func(t *testing.T) {
		tracker := newFilterScoreTracker()
		tracker.record(&policy.Score{
			QrId:            "debian8-filter",
			Type:            policy.ScoreType_Error,
			Value:           0,
			ScoreCompletion: 100,
		})
		assert.Empty(t, tracker.passing())
	})

	t.Run("queries are tracked independently", func(t *testing.T) {
		tracker := newFilterScoreTracker()
		tracker.record(filterScore("debian8-filter", 100))
		tracker.record(filterScore("debian11-filter", 100))
		tracker.record(filterScore("debian8-filter", 0))

		passing := tracker.passing()
		assert.NotContains(t, passing, "debian8-filter")
		assert.Contains(t, passing, "debian11-filter")
	})

	t.Run("nil scores are ignored", func(t *testing.T) {
		tracker := newFilterScoreTracker()
		tracker.record(nil)
		assert.Empty(t, tracker.passing())
	})
}

type rawRecorder struct {
	mu      sync.Mutex
	results map[string]*llx.RawResult
}

func (r *rawRecorder) SinkData(results []*llx.RawResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, res := range results {
		r.results[res.CodeID] = res
	}
}

// TestExecuteResolvedPolicy_WithDatapointCollector: an added collector sees
// the raw datapoint results of the run, the value as the query produced it.
func TestExecuteResolvedPolicy_WithDatapointCollector(t *testing.T) {
	ctx := context.Background()
	runtime := testutils.LinuxMock()
	_, srv, err := inmemory.NewServices(runtime)
	require.NoError(t, err)

	bundle, err := policy.BundleFromYAML([]byte(`
owner_mrn: //test.sth
policies:
  - uid: collector-policy
    name: collector-policy
    groups:
    - filters: asset.name == "asset1"
      queries:
      - uid: asset-name
queries:
  - uid: asset-name
    title: asset-name
    mql: asset.name
`))
	require.NoError(t, err)
	_, err = srv.SetBundle(ctx, bundle)
	require.NoError(t, err)
	_, err = srv.Assign(ctx, &policy.PolicyAssignment{AssetMrn: "asset1", PolicyMrns: []string{"//test.sth/policies/collector-policy"}})
	require.NoError(t, err)
	rp, err := srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{
		AssetMrn:     "asset1",
		AssetFilters: []*policy.Mquery{{Mql: `asset.name == "asset1"`}},
	})
	require.NoError(t, err)

	rec := &rawRecorder{results: map[string]*llx.RawResult{}}
	require.NoError(t, ExecuteResolvedPolicy(ctx, runtime, srv, "asset1", rp, mql.DefaultFeatures, nil, WithDatapointCollector(rec)))

	var codeID string
	for _, eq := range rp.ExecutionJob.Queries {
		code := eq.Code.CodeV2
		codeID = code.Checksums[code.Entrypoints()[0]]
	}
	require.Contains(t, rec.results, codeID)
	// Measured: the LinuxMock asset is named "arch".
	assert.Equal(t, "arch", rec.results[codeID].Data.Value)
}
