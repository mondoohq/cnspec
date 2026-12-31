// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"errors"
	"sort"
	"sync"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/findingexchange"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
)

// findingsBatchSize is the number of findings converted before they are
// written as one transaction. It bounds what the conversion holds; the
// number of findings per scan is not bounded.
const findingsBatchSize = 500

// findingsWatcherUID names the field reads the findings conversion makes.
const findingsWatcherUID = "cnspec-findings"

// findingsQuery is one execution query that constructs finding.exchange.
type findingsQuery struct {
	checksum string
	sources  findingexchange.QuerySources
	// codeIDs are the query's results the datapoint collector receives. A
	// query with none constructs findings the scan never sees.
	codeIDs []string
}

// findingsCollector watches the raw datapoint results of the queries that
// construct finding.exchange while the policy executes, and afterwards
// writes their findings and observed sources through a FindingsStore. It
// keeps the last raw result per code id of those queries only: the raw
// result is the one place a nested field error is still visible (stored
// results keep only a block's data).
type findingsCollector struct {
	queries []findingsQuery

	mu      sync.Mutex
	wanted  map[string]struct{}
	results map[string]*llx.RawResult
}

// newFindingsCollector returns a collector for the queries of the resolved
// policy that construct finding.exchange, or nil when there are none.
func newFindingsCollector(rp *policy.ResolvedPolicy) *findingsCollector {
	collected := rp.GetCollectorJob().GetDatapoints()
	c := &findingsCollector{wanted: map[string]struct{}{}, results: map[string]*llx.RawResult{}}
	for checksum, eq := range rp.GetExecutionJob().GetQueries() {
		if eq.GetCompileError() != "" || eq.GetCode().GetCodeV2() == nil {
			continue
		}
		sources := findingexchange.SourcesInCode(eq.GetCode())
		if !sources.Constructs() {
			continue
		}
		code := eq.GetCode().GetCodeV2()
		ids := map[string]struct{}{}
		for _, ref := range append(code.Entrypoints(), code.Datapoints()...) {
			if id := code.Checksums[ref]; id != "" {
				ids[id] = struct{}{}
			}
		}
		for _, id := range eq.GetDatapoints() {
			ids[id] = struct{}{}
		}
		q := findingsQuery{checksum: checksum, sources: sources}
		for id := range ids {
			if _, ok := collected[id]; ok {
				q.codeIDs = append(q.codeIDs, id)
				c.wanted[id] = struct{}{}
			}
		}
		sort.Strings(q.codeIDs)
		c.queries = append(c.queries, q)
	}
	if len(c.queries) == 0 {
		return nil
	}
	sort.Slice(c.queries, func(i, j int) bool { return c.queries[i].checksum < c.queries[j].checksum })
	return c
}

// SinkData implements executor.DatapointCollector. The last result of a
// code id is the current one.
func (c *findingsCollector) SinkData(results []*llx.RawResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range results {
		if r == nil {
			continue
		}
		if _, ok := c.wanted[r.CodeID]; ok {
			c.results[r.CodeID] = r
		}
	}
}

// findingReader reads all fields of one finding.exchange resource by id.
type findingReader func(id string) (findingexchange.Values, error)

// write converts the findings of every watched query and writes them in
// batches, then writes the observed sources (findingexchange.Observed has
// the rule). A finding that cannot be read or converted is skipped and
// makes the sources of its query incomplete. The raw results are released
// when it returns.
func (c *findingsCollector) write(ctx context.Context, store policy.FindingsStore, assetMrn string, read findingReader) error {
	c.mu.Lock()
	results := c.results
	c.results = map[string]*llx.RawResult{}
	c.mu.Unlock()

	observed := findingexchange.NewObserved()
	batch := make([]*fex.FindingDocument, 0, findingsBatchSize)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := store.WriteFindings(ctx, assetMrn, batch)
		batch = batch[:0]
		return err
	}
	written, skipped := 0, 0

	for _, q := range c.queries {
		if len(q.codeIDs) == 0 {
			// The scan never sees this query's results, so it cannot speak
			// for its sources.
			for source := range q.sources.Sources {
				observed.MarkIncomplete(source)
			}
			continue
		}

		ran, errored := false, false
		var writeErr error
		for _, id := range q.codeIDs {
			res, ok := results[id]
			if !ok {
				errored = true // part of the query's results never arrived
				continue
			}
			ran = true
			if findingexchange.InspectResult(res.Data, func(resourceID string) {
				if writeErr != nil {
					return
				}
				values, err := read(resourceID)
				if err == nil {
					var f *fex.FindingExchange
					if f, err = findingexchange.Convert(values); err == nil {
						batch = append(batch, findingexchange.Document(f))
						written++
						if len(batch) == findingsBatchSize {
							writeErr = flush()
						}
						return
					}
				}
				skipped++
				log.Debug().Err(err).Str("finding", resourceID).Msg("skipping finding that cannot be read")
				for source := range q.sources.Sources {
					observed.MarkIncomplete(source)
				}
			}) {
				errored = true
			}
			if writeErr != nil {
				return writeErr
			}
		}
		observed.Query(q.sources, ran, errored)
	}
	if err := flush(); err != nil {
		return err
	}

	states := observed.Sources()
	sources := make([]policy.FindingSource, len(states))
	for i := range states {
		sources[i] = policy.FindingSource{Source: states[i].Source, Complete: states[i].Complete}
	}
	if err := store.WriteFindingSources(ctx, assetMrn, sources); err != nil {
		return err
	}
	log.Debug().Str("asset", assetMrn).Int("findings", written).Int("skipped", skipped).
		Int("sources", len(sources)).Msg("stored findings stated by queries")
	return nil
}

// runtimeFindingReader reads finding.exchange fields from the runtime that
// created the resources. Every field is read, whatever the query's block
// listed: the resource stays in the provider's cache for the asset's scan.
func runtimeFindingReader(runtime llx.Runtime) findingReader {
	return func(id string) (findingexchange.Values, error) {
		res := &llx.MockResource{Name: findingexchange.ResourceName, ID: id}
		return findingexchange.ValuesFromFields(func(field string) (any, error) {
			var value any
			var fieldErr error
			answered := false
			err := runtime.WatchAndUpdate(res, field, findingsWatcherUID, func(v any, e error) {
				value, fieldErr, answered = v, e, true
			})
			if err != nil {
				return nil, err
			}
			if fieldErr != nil {
				return nil, fieldErr
			}
			if !answered {
				return nil, errors.New("no value for finding.exchange." + field)
			}
			return value, nil
		})
	}
}
