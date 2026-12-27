// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/datalakes/inmemory"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/executor"
	"go.mondoo.com/cnspec/policy/findingexchange"
	"go.mondoo.com/cnspec/policy/scandb"
	mql "go.mondoo.com/mql"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
	"go.mondoo.com/mql/types"
)

// fakeFindingsStore records what the collector writes.
type fakeFindingsStore struct {
	batches [][]*fex.FindingDocument
	sources []policy.FindingSource
	failAt  int // fail the n-th WriteFindings call (1-based); 0 never
}

func (f *fakeFindingsStore) KeepsFindings(string) bool { return true }

func (f *fakeFindingsStore) WriteFindings(_ context.Context, _ string, findings []*fex.FindingDocument) error {
	if f.failAt == len(f.batches)+1 {
		return errors.New("disk full")
	}
	f.batches = append(f.batches, append([]*fex.FindingDocument(nil), findings...))
	return nil
}

func (f *fakeFindingsStore) WriteFindingSources(_ context.Context, _ string, sources []policy.FindingSource) error {
	f.sources = append(f.sources, sources...)
	return nil
}

func (f *fakeFindingsStore) ids() []string {
	var res []string
	for _, b := range f.batches {
		for _, d := range b {
			res = append(res, d.GetFex().GetSource().GetName()+"/"+d.GetFex().GetId())
		}
	}
	return res
}

var fxType = string(types.Resource(findingexchange.ResourceName))

// findingQuery builds an execution query whose code constructs
// finding.exchange with the given literal source (or a non-literal one when
// source is ""), inside a block so its result keeps the resource reference,
// with one entrypoint whose result checksum is codeID. The chunk shape is
// the one mqlc emits for `list { finding.exchange(source: "...", ...) }`.
func findingQuery(source string, codeID string) *policy.ExecutionQuery {
	srcArg := llx.StringPrimitive(source)
	if source == "" {
		srcArg = llx.RefPrimitiveV2(2<<32 | 1)
	}
	code := &llx.CodeV2{
		Blocks: []*llx.Block{
			{
				Chunks: []*llx.Chunk{
					{Call: llx.Chunk_PRIMITIVE, Primitive: llx.ArrayPrimitive(nil, types.String)},
					{Call: llx.Chunk_FUNCTION, Id: "{}", Function: &llx.Function{Type: string(types.Array(types.Block)), Binding: 1<<32 | 1}},
				},
				Entrypoints: []uint64{1<<32 | 2},
			},
			{
				Chunks: []*llx.Chunk{
					{Call: llx.Chunk_PRIMITIVE, Primitive: &llx.Primitive{Type: string(types.String)}},
					{Call: llx.Chunk_FUNCTION, Id: findingexchange.ResourceName, Function: &llx.Function{
						Type: fxType, Args: []*llx.Primitive{llx.StringPrimitive("source"), srcArg, llx.StringPrimitive("ref"), llx.RefPrimitiveV2(2<<32 | 1)},
					}},
					{Call: llx.Chunk_FUNCTION, Id: "{}", Function: &llx.Function{Type: string(types.Block), Binding: 2<<32 | 2}},
				},
			},
		},
		Checksums: map[uint64]string{1<<32 | 2: codeID},
	}
	return &policy.ExecutionQuery{Checksum: "q-" + codeID, Code: &llx.CodeBundle{CodeV2: code}}
}

func resolvedPolicyWith(queries ...*policy.ExecutionQuery) *policy.ResolvedPolicy {
	rp := &policy.ResolvedPolicy{
		ExecutionJob: &policy.ExecutionJob{Queries: map[string]*policy.ExecutionQuery{}},
		CollectorJob: &policy.CollectorJob{Datapoints: map[string]*policy.DataQueryInfo{}},
	}
	for _, q := range queries {
		rp.ExecutionJob.Queries[q.Checksum] = q
		for _, id := range q.Code.CodeV2.Checksums {
			rp.CollectorJob.Datapoints[id] = &policy.DataQueryInfo{}
		}
	}
	return rp
}

// listResult is the raw result of a findings query: one block per finding
// holding the resource reference, as the executor produces it.
func listResult(codeID string, ids ...string) *llx.RawResult {
	var items []any
	for _, id := range ids {
		items = append(items, map[string]any{
			"_": &llx.RawData{Type: types.Resource(findingexchange.ResourceName), Value: &llx.MockResource{Name: findingexchange.ResourceName, ID: id}},
		})
	}
	return &llx.RawResult{CodeID: codeID, Data: &llx.RawData{Type: types.Array(types.Block), Value: items}}
}

// readerOf answers reads from the given findings, keyed by resource id; a
// missing id fails the read.
func readerOf(m map[string]findingexchange.Values) findingReader {
	return func(id string) (findingexchange.Values, error) {
		v, ok := m[id]
		if !ok {
			return findingexchange.Values{}, errors.New("resource gone")
		}
		return v, nil
	}
}

func TestNewFindingsCollector(t *testing.T) {
	// Synthetic: only queries that construct finding.exchange are watched,
	// and only their collected results.
	other := &policy.ExecutionQuery{Checksum: "q-other", Code: &llx.CodeBundle{CodeV2: &llx.CodeV2{
		Blocks:    []*llx.Block{{Chunks: []*llx.Chunk{{Call: llx.Chunk_PRIMITIVE, Primitive: llx.IntPrimitive(1)}}, Entrypoints: []uint64{1<<32 | 1}}},
		Checksums: map[uint64]string{1<<32 | 1: "d-other"},
	}}}
	assert.Nil(t, newFindingsCollector(resolvedPolicyWith(other)), "no query constructs findings")

	failed := findingQuery("yara", "d-failed")
	failed.CompileError = "boom"
	assert.Nil(t, newFindingsCollector(resolvedPolicyWith(failed)), "a query that failed to compile does not run")

	c := newFindingsCollector(resolvedPolicyWith(other, findingQuery("yara", "d-yara")))
	require.NotNil(t, c)
	require.Len(t, c.queries, 1)
	assert.Equal(t, []string{"d-yara"}, c.queries[0].codeIDs)

	c.SinkData([]*llx.RawResult{listResult("d-other"), listResult("d-yara", "a"), nil})
	assert.Contains(t, c.results, "d-yara")
	assert.NotContains(t, c.results, "d-other", "results of other queries are not kept")
}

func TestFindingsCollectorWrite(t *testing.T) {
	ctx := context.Background()
	values := map[string]findingexchange.Values{
		"y1":  {ID: "1", Source: "yara", Ref: "EICAR", Severity: "high", FilePath: "/tmp/eicar.com"},
		"y2":  {ID: "2", Source: "yara", Ref: "EICAR"},
		"t1":  {ID: "1", Source: "trivy", Ref: "AVD-1"},
		"n1":  {ID: "n", Source: "custom", Ref: "r"},
		"bad": {ID: "x", Source: "osv", Ref: "r", Severity: "urgent"},
	}

	c := newFindingsCollector(resolvedPolicyWith(
		findingQuery("yara", "d-yara"),
		findingQuery("trivy", "d-trivy-clean"),
		findingQuery("trivy", "d-trivy-failed"),
		findingQuery("gitleaks", "d-gitleaks"), // ran clean, found nothing
		findingQuery("semgrep", "d-semgrep"),   // never ran
		findingQuery("", "d-nonliteral"),
		findingQuery("osv", "d-osv"),
		findingQuery("clamav", "d-clamav"),
	))
	require.NotNil(t, c)

	trivyFailed := listResult("d-trivy-failed", "t1")
	trivyFailed.Data.Value = append(trivyFailed.Data.Value.([]any), map[string]any{
		"field": &llx.RawData{Type: types.String, Error: errors.New("permission denied")},
	})
	c.SinkData([]*llx.RawResult{
		{CodeID: "d-yara", Data: &llx.RawData{Error: errors.New("an earlier failure, replaced")}},
		listResult("d-yara", "y1", "y2"),
		listResult("d-trivy-clean"),
		trivyFailed,
		listResult("d-gitleaks"),
		listResult("d-nonliteral", "n1"),
		listResult("d-osv", "bad"),
		listResult("d-clamav", "gone"),
	})

	store := &fakeFindingsStore{}
	require.NoError(t, c.write(ctx, store, "asset1", readerOf(values)))

	assert.ElementsMatch(t, []string{"yara/1", "yara/2", "trivy/1", "custom/n"}, store.ids(),
		"every readable finding is written, also those of a failed query and a non-literal source")
	assert.Equal(t, []policy.FindingSource{
		{Source: "clamav", Complete: false},  // its finding could not be read
		{Source: "gitleaks", Complete: true}, // zero findings, still observed
		{Source: "osv", Complete: false},     // its finding did not convert
		{Source: "trivy", Complete: false},   // one of its queries had a nested error
		{Source: "yara", Complete: true},     // the replaced error does not count
	}, store.sources, "semgrep never ran and the non-literal query observes nothing")
	assert.Empty(t, c.results, "the raw results are released")
}

func TestFindingsCollectorWrite_Batches(t *testing.T) {
	ctx := context.Background()
	n := 2*findingsBatchSize + 1
	ids := make([]string, n)
	values := map[string]findingexchange.Values{}
	for i := range ids {
		ids[i] = fmt.Sprintf("r%d", i)
		values[ids[i]] = findingexchange.Values{ID: ids[i], Source: "yara", Ref: "rule"}
	}
	c := newFindingsCollector(resolvedPolicyWith(findingQuery("yara", "d")))
	c.SinkData([]*llx.RawResult{listResult("d", ids...)})

	store := &fakeFindingsStore{}
	require.NoError(t, c.write(ctx, store, "asset1", readerOf(values)))
	require.Len(t, store.batches, 3)
	assert.Len(t, store.batches[0], findingsBatchSize)
	assert.Len(t, store.batches[1], findingsBatchSize)
	assert.Len(t, store.batches[2], 1)
	assert.Equal(t, []policy.FindingSource{{Source: "yara", Complete: true}}, store.sources)

	// A failed write stops the conversion and records no observed source,
	// so nothing is closed on account of a half-written scan.
	c = newFindingsCollector(resolvedPolicyWith(findingQuery("yara", "d")))
	c.SinkData([]*llx.RawResult{listResult("d", ids...)})
	failing := &fakeFindingsStore{failAt: 2}
	require.Error(t, c.write(ctx, failing, "asset1", readerOf(values)))
	assert.Empty(t, failing.sources)
}

func TestFindingsCollectorWrite_UncollectedQuery(t *testing.T) {
	// Synthetic: a query whose results the collector job never collects
	// (a check, not a data query) states findings the scan cannot see; its
	// source is not complete even when another query observed it.
	ctx := context.Background()
	hidden := findingQuery("yara", "d-hidden")
	rp := resolvedPolicyWith(findingQuery("yara", "d-yara"), hidden)
	delete(rp.CollectorJob.Datapoints, "d-hidden")

	c := newFindingsCollector(rp)
	c.SinkData([]*llx.RawResult{listResult("d-yara")})
	store := &fakeFindingsStore{}
	require.NoError(t, c.write(ctx, store, "asset1", readerOf(nil)))
	assert.Equal(t, []policy.FindingSource{{Source: "yara", Complete: false}}, store.sources)
}

// TestFindingsEndToEnd runs real queries through the executor against the
// mock runtime and writes their findings into a scan database. It needs an
// mql whose core provider has the finding.exchange resource (not yet
// released); with the pinned release it is skipped.
func TestFindingsEndToEnd(t *testing.T) {
	ctx := context.Background()
	runtime := testutils.LinuxMock()
	if runtime.Schema().Lookup(findingexchange.ResourceName) == nil {
		t.Skip("the mql in go.mod has no finding.exchange resource")
	}

	assetMrn := "asset1"
	path := filepath.Join(t.TempDir(), "scan.db")
	store, err := scandb.NewSqliteScanDataStore(path, assetMrn, scandb.WithWriteTimeChecksums())
	require.NoError(t, err)
	defer store.Close() //nolint:errcheck
	db, srv, err := inmemory.NewServices(runtime, inmemory.WithDataWriter(scandb.NewScanDataStoreWrapper(store, assetMrn)))
	require.NoError(t, err)

	bundle, err := policy.BundleFromYAML([]byte(`
owner_mrn: //test.sth
policies:
  - uid: findings
    name: findings
    groups:
    - filters: asset.name == "asset1"
      queries:
      - uid: yara
      - uid: trivy
      - uid: dynamic
queries:
  - uid: yara
    title: yara
    mql: |
      ["eicar.com", "other.bin"] { finding.exchange(source: "YARA", ref: "EICAR", category: "malware", severity: "high", filePath: "/tmp/" + _, description: "matched") }
  - uid: trivy
    title: trivy
    mql: |
      ["x"].where(_ == "none") { finding.exchange(source: "trivy", ref: _) }
  - uid: dynamic
    title: dynamic
    mql: |
      s = "custom"
      finding.exchange(source: s, ref: "r1", summary: "dynamic source")
`))
	require.NoError(t, err)
	_, err = srv.SetBundle(ctx, bundle)
	require.NoError(t, err)
	_, err = srv.Assign(ctx, &policy.PolicyAssignment{AssetMrn: assetMrn, PolicyMrns: []string{"//test.sth/policies/findings"}})
	require.NoError(t, err)
	rp, err := srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{
		AssetMrn:     assetMrn,
		AssetFilters: []*policy.Mquery{{Mql: `asset.name == "asset1"`}},
	})
	require.NoError(t, err)

	require.True(t, db.KeepsFindings(assetMrn))
	c := newFindingsCollector(rp)
	require.NotNil(t, c)
	require.NoError(t, executor.ExecuteResolvedPolicy(ctx, runtime, srv, assetMrn, rp, mql.DefaultFeatures, nil, executor.WithDatapointCollector(c)))
	_, err = policy.WaitUntilDone(srv, assetMrn, assetMrn, time.Second)
	require.NoError(t, err)
	require.NoError(t, c.write(ctx, db, assetMrn, runtimeFindingReader(runtime)))

	var got []*fex.FindingExchange
	require.NoError(t, store.StreamFindings(ctx, func(doc *fex.FindingDocument) error {
		got = append(got, doc.GetFex())
		return nil
	}))
	require.Len(t, got, 3)
	byPath := map[string]*fex.FindingExchange{}
	for _, f := range got {
		if f.GetSource().GetName() == "yara" {
			byPath[f.GetEvidences()[0].GetFile().GetPath()] = f
		}
	}
	eicar := byPath["/tmp/eicar.com"]
	require.NotNil(t, eicar)
	// description and filePath are not in the block's default fields
	// (source ref severity): they are read from the runtime.
	assert.Equal(t, "matched", eicar.GetDetails().GetDescription())
	assert.Equal(t, fex.FindingDetail_CATEGORY_MALWARE, eicar.GetDetails().GetCategory())
	assert.Equal(t, fex.SeverityRating_SEVERITY_RATING_HIGH, eicar.GetDetails().GetSeverity().GetRating())
	assert.Equal(t, "EICAR", eicar.GetSummary(), "summary falls back to the ref")
	assert.Len(t, eicar.GetId(), 16, "the resource derived the id")
	assert.NotNil(t, byPath["/tmp/other.bin"])

	sources, err := store.GetFindingSources(ctx)
	require.NoError(t, err)
	assert.Equal(t, []policy.FindingSource{
		{Source: "trivy", Complete: true},
		{Source: "yara", Complete: true},
	}, sources, "the non-literal source observes nothing; trivy found nothing and is complete")
}
