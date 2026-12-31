// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package findingexchange

import (
	"sort"
)

// SourceState is one finding source a scan observed.
type SourceState struct {
	Source   string
	Complete bool
}

// Observed works out which finding sources a scan observed, and which of
// them completely. The rule:
//
//   - only queries whose compiled code constructs finding.exchange with a
//     literal source count, and only for that source (see SourcesInCode);
//   - a query that did not run (no result arrived) counts for nothing;
//   - a source is observed when at least one such query ran and returned
//     without error, nested errors included (see InspectResult);
//   - an observed source is complete when none of its queries errored, all
//     of its constructions are readable, and none of its findings failed to
//     read or convert (MarkIncomplete).
//
// Only a complete source lets an importer close the source's earlier
// findings by their absence. It holds one small entry per source, never
// anything per finding.
type Observed struct {
	sources map[string]*sourceCounts
}

type sourceCounts struct {
	ok, errored int
	incomplete  bool
}

// NewObserved returns an empty tracker.
func NewObserved() *Observed {
	return &Observed{sources: map[string]*sourceCounts{}}
}

func (o *Observed) get(source string) *sourceCounts {
	c, ok := o.sources[source]
	if !ok {
		c = &sourceCounts{}
		o.sources[source] = c
	}
	return c
}

// Query records one query: its sources, whether it ran, and whether it
// errored.
func (o *Observed) Query(q QuerySources, ran bool, errored bool) {
	if !ran {
		return
	}
	for source, readable := range q.Sources {
		c := o.get(source)
		if errored {
			c.errored++
		} else {
			c.ok++
		}
		if !readable {
			c.incomplete = true
		}
	}
}

// MarkIncomplete records that a finding of source could not be read or
// converted, so the scan does not hold all of the source's findings.
func (o *Observed) MarkIncomplete(source string) {
	o.get(source).incomplete = true
}

// Sources returns the observed sources, ordered by name.
func (o *Observed) Sources() []SourceState {
	var res []SourceState
	for source, c := range o.sources {
		if c.ok == 0 {
			continue
		}
		res = append(res, SourceState{Source: source, Complete: c.errored == 0 && !c.incomplete})
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Source < res[j].Source })
	return res
}
