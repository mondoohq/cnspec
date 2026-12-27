// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/findingexchange"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
)

// Findings streamed by providers (mql ADR-202612141344, cnspec ADR 0024).
//
// A provider can hand findings to the host while a query runs, without
// making each one an MQL resource. The scan installs a sink on the asset's
// runtime that writes every batch into the scan file through the same
// FindingsStore the finding.exchange route uses, and after the asset's scan
// it records the runtime's verdict per source in finding_sources.

// errNoScanFile is what the sink answers a batch with while it has no scan
// file to write into: before the asset's scan opened its file, after it
// closed it, or when the scan's data store keeps no findings. The runtime
// then counts the batch as rejected and the source as incomplete.
var errNoScanFile = errors.New("the scan has no file for findings of this asset")

// maxDroppedReasons bounds the reasons the sink keeps per source.
const maxDroppedReasons = 4

// streamedFindings is the findings sink of one asset's runtime. It is
// installed before the scan of the asset opens its scan file, and bound to
// the file's store once it does. It keeps one small entry per source that
// had documents dropped, never anything per finding.
type streamedFindings struct {
	// mu guards the binding. It is held across a write, so finish waits for
	// a write in progress and nothing is written after the store is gone.
	mu       sync.Mutex
	store    policy.FindingsStore
	assetMrn string
	dropped  map[string]*droppedFindings
}

// droppedFindings counts the documents of one source the sink did not store
// because they cannot be normalized (findingexchange.Normalize).
type droppedFindings struct {
	count   uint64
	reasons []string
}

var _ providers.FindingsSink = (*streamedFindings)(nil)

// findingsRuntime is the part of providers.Runtime the scan uses for finding
// streams.
type findingsRuntime interface {
	SetFindingsSink(sink providers.FindingsSink)
	FinishFindings() []providers.FindingSourceVerdict
}

// keepsStreamedFindings reports whether a scan run with ctx writes a scan
// file, the only data store that keeps findings. It is the switch WithServices
// takes the SQLite datalake on, read before that datalake exists, because the
// sink is installed when the asset's scan starts.
func keepsStreamedFindings(ctx context.Context) bool {
	return mql.IsFeatureActive(ctx, mql.UploadResultsV2)
}

// installFindingsSink installs a findings sink on the asset's runtime when
// the scan keeps findings, and returns it; it returns nil otherwise. It takes
// the streams every provider of the runtime opens afterwards, including the
// providers connected before it was installed: mql's runtime decides whether
// a sink exists when a stream is opened, not when a provider connects.
func installFindingsSink(ctx context.Context, runtime findingsRuntime) *streamedFindings {
	if runtime == nil || !keepsStreamedFindings(ctx) {
		return nil
	}
	sink := &streamedFindings{}
	runtime.SetFindingsSink(sink)
	return sink
}

// bind points the sink at the scan file of the asset. A store that does not
// keep findings for assetMrn leaves it unbound.
func (s *streamedFindings) bind(store policy.FindingsStore, assetMrn string) {
	if s == nil || store == nil || !store.KeepsFindings(assetMrn) {
		return
	}
	s.mu.Lock()
	s.store, s.assetMrn = store, assetMrn
	s.mu.Unlock()
}

// WriteFindings implements providers.FindingsSink. Each document is
// normalized the way the finding.exchange route converts its findings, so
// both routes store the same fields within the same bounds. A document that
// cannot be normalized is dropped and makes its source incomplete at finish;
// the others are written. An error from the store fails the batch.
func (s *streamedFindings) WriteFindings(ctx context.Context, source string, docs []*fex.FindingDocument) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.store == nil {
		return errNoScanFile
	}

	batch := make([]*fex.FindingDocument, 0, len(docs))
	for _, doc := range docs {
		f, err := findingexchange.Normalize(doc)
		if err == nil && f.GetSource().GetName() != source {
			err = fmt.Errorf("%w: source %q is not the stream's", findingexchange.ErrInvalid, f.GetSource().GetName())
		}
		if err != nil {
			s.drop(source, err)
			continue
		}
		batch = append(batch, findingexchange.Document(f))
	}
	if len(batch) == 0 {
		return nil
	}
	return s.store.WriteFindings(ctx, s.assetMrn, batch)
}

// drop records a dropped document. Called with mu held.
func (s *streamedFindings) drop(source string, err error) {
	if s.dropped == nil {
		s.dropped = map[string]*droppedFindings{}
	}
	d := s.dropped[source]
	if d == nil {
		d = &droppedFindings{}
		s.dropped[source] = d
	}
	d.count++
	if len(d.reasons) < maxDroppedReasons {
		d.reasons = append(d.reasons, err.Error())
	}
}

// finish closes the books for the asset: it unbinds the sink, so nothing is
// written once it returns, takes the runtime's verdict per streamed source and
// records each in the scan file. Completeness is AND-merged by the store with
// what the finding.exchange route recorded for the same source.
//
// A source is recorded complete only when the runtime saw it complete, the
// sink dropped none of its documents, and the asset's scan succeeded (scanErr
// is nil). A failed or cancelled scan keeps what was written, and records
// every streamed source incomplete, never absent: the source was observed,
// but only partly, and the queries of the same source on the finding.exchange
// route may not have finished either.
//
// It is called with a context that is not cancelled with the scan, so the
// verdict of a cancelled scan is still written.
func (s *streamedFindings) finish(ctx context.Context, runtime findingsRuntime, scanErr error) error {
	if s == nil || runtime == nil {
		return nil
	}
	s.mu.Lock()
	store, assetMrn, dropped := s.store, s.assetMrn, s.dropped
	s.store, s.assetMrn, s.dropped = nil, "", nil
	s.mu.Unlock()

	verdicts := runtime.FinishFindings()
	if len(verdicts) == 0 {
		return nil
	}

	sources := make([]policy.FindingSource, 0, len(verdicts))
	for _, v := range verdicts {
		reasons := v.Reasons
		if d := dropped[v.Source]; d != nil {
			reasons = append(reasons, fmt.Sprintf("%d findings could not be stored: %s", d.count, strings.Join(d.reasons, "; ")))
		}
		if scanErr != nil {
			reasons = append(reasons, "the scan of the asset failed: "+scanErr.Error())
		}
		complete := v.Complete && len(reasons) == 0
		if !complete {
			log.Warn().Str("asset", assetMrn).Str("source", v.Source).
				Uint64("accepted", v.Accepted).Uint64("rejected", v.Rejected).
				Strs("reasons", reasons).
				Msg("findings streamed for this source are incomplete")
		}
		sources = append(sources, policy.FindingSource{Source: v.Source, Complete: complete})
	}

	if store == nil {
		// Nothing was written for these sources, and there is no file to say
		// so in: the scan never opened one.
		log.Debug().Int("sources", len(sources)).Msg("no scan file for the verdicts of streamed findings")
		return nil
	}
	return store.WriteFindingSources(ctx, assetMrn, sources)
}
