// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scanstats

import (
	"container/heap"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Query timings keep the slowest queries of a run for the support bundle, so
// "the scan took too long" can be traced to the checks that took the time.
// Recording is off unless a support bundle turns it on; while off,
// RecordQuery costs one atomic load.

// maxSlowQueries bounds what is kept: a run executes thousands of queries.
const maxSlowQueries = 25

// maxQuerySource bounds the query text kept per entry. The full text of every
// query is already in the bundle (resolved_mql_bundle.mql.yaml); this is
// enough to recognize it.
const maxQuerySource = 200

// QueryTiming is one query's execution time.
type QueryTiming struct {
	CodeID    string  `json:"code_id"`
	Source    string  `json:"source,omitempty"`
	DurationS float64 `json:"duration_s"`
	duration  time.Duration
}

// QueryTimings summarizes a run's queries.
type QueryTimings struct {
	Count   int64         `json:"count"`
	TotalS  float64       `json:"total_s"`
	Slowest []QueryTiming `json:"slowest,omitempty"`
}

type slowHeap []QueryTiming

func (h slowHeap) Len() int           { return len(h) }
func (h slowHeap) Less(i, j int) bool { return h[i].duration < h[j].duration }
func (h slowHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *slowHeap) Push(x any)        { *h = append(*h, x.(QueryTiming)) }
func (h *slowHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

var queryTimings struct {
	enabled atomic.Bool
	mu      sync.Mutex
	count   int64
	total   time.Duration
	slow    slowHeap
}

// StartQueryTimings starts recording query execution times.
func StartQueryTimings() {
	queryTimings.mu.Lock()
	queryTimings.count, queryTimings.total, queryTimings.slow = 0, 0, nil
	queryTimings.mu.Unlock()
	queryTimings.enabled.Store(true)
}

// RecordQuery records one query's execution time. A no-op unless recording.
func RecordQuery(codeID, source string, d time.Duration) {
	if !queryTimings.enabled.Load() {
		return
	}
	qt := &queryTimings
	qt.mu.Lock()
	defer qt.mu.Unlock()
	qt.count++
	qt.total += d
	if len(qt.slow) >= maxSlowQueries && d <= qt.slow[0].duration {
		return
	}
	if len(source) > maxQuerySource {
		source = source[:maxQuerySource] + "…"
	}
	heap.Push(&qt.slow, QueryTiming{CodeID: codeID, Source: source, duration: d, DurationS: d.Seconds()})
	if len(qt.slow) > maxSlowQueries {
		heap.Pop(&qt.slow)
	}
}

// StopQueryTimings stops recording and returns the summary, slowest first.
func StopQueryTimings() QueryTimings {
	queryTimings.enabled.Store(false)
	qt := &queryTimings
	qt.mu.Lock()
	defer qt.mu.Unlock()
	out := QueryTimings{Count: qt.count, TotalS: qt.total.Seconds()}
	out.Slowest = append(out.Slowest, qt.slow...)
	sort.Slice(out.Slowest, func(i, j int) bool { return out.Slowest[i].duration > out.Slowest[j].duration })
	qt.slow = nil
	return out
}
