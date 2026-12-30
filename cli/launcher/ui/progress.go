// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bufio"
	"encoding/json"
	"io"
	"slices"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"go.mondoo.com/cnspec/cli/progress"
)

// A scan's progress comes from cnspec's machine-readable progress stream:
// the child writes NDJSON events to fd 3 (MONDOO_PROGRESS_STREAM=fd:3).
// The reader keeps the state and only nudges the UI, so the child never
// waits on the screen. Without the stream (Windows, or a stream version
// this UI does not know) the scan screen shows its spinner.

// scanProgressMsg tells the UI the progress changed.
type scanProgressMsg struct{ run *scanRun }

// assetProgress is one asset of a running scan.
type assetProgress struct {
	num      int
	name     string
	platform string
	percent  float64 // 0..1
	score    string  // as the scanner reports it, e.g. "69 B"; "" before it is done
	state    string  // "" while it runs, then completed, errored or not_applicable
}

// progressState is what the stream said so far.
type progressState struct {
	mu         sync.Mutex
	ok         bool // a version 1 stream started
	ignored    bool // the stream has a version this UI does not read
	discovered int
	filtered   int
	total      int
	done       int
	finished   bool
	assets     map[string]*assetProgress
	order      []string
	sorted     bool // order is by num; snapshot sorts it when not
	lastNudge  time.Time
}

// progressSnapshot is a copy of the state, for drawing: the totals, and
// the first assets, as many as the screen shows.
type progressSnapshot struct {
	ok                bool
	discovered, total int
	done              int
	finished          bool
	count             int     // the assets the stream named
	pct               float64 // overall, 0..1
	assets            []assetProgress
}

// snapshot copies the state with at most n assets, in order.
func (p *progressState) snapshot(n int) progressSnapshot {
	if p == nil {
		return progressSnapshot{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.sorted {
		slices.SortStableFunc(p.order, func(a, b string) int { return p.assets[a].num - p.assets[b].num })
		p.sorted = true
	}
	s := progressSnapshot{ok: p.ok && !p.ignored, discovered: p.discovered, total: p.total, done: p.done,
		finished: p.finished, count: len(p.order)}
	// overall: the assets done, and the share of those still running
	sum := 0.0
	for _, a := range p.assets {
		if a.state != "" {
			sum++
		} else {
			sum += a.percent
		}
	}
	if total := max(p.total, len(p.order)); total > 0 {
		s.pct = min(sum/float64(total), 1)
	}
	s.assets = make([]assetProgress, 0, min(n, len(p.order)))
	for _, k := range p.order[:min(n, len(p.order))] {
		s.assets = append(s.assets, *p.assets[k])
	}
	return s
}

// apply takes one event.
func (p *progressState) apply(e progress.StreamEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e.Event == progress.EventScanStart {
		p.ok, p.ignored = e.Version == progress.StreamVersion, e.Version != progress.StreamVersion
		return
	}
	if !p.ok || p.ignored {
		return
	}
	asset := func() *assetProgress {
		if p.assets == nil {
			p.assets = map[string]*assetProgress{}
		}
		a := p.assets[e.Index]
		if a == nil {
			a = &assetProgress{num: e.Num}
			p.assets[e.Index] = a
			p.order = append(p.order, e.Index)
			p.sorted = false
		}
		return a
	}
	switch e.Event {
	case progress.EventDiscovered:
		p.discovered = e.Discovered
	case progress.EventFiltered:
		p.filtered = e.Filtered
	case progress.EventAssetAdded:
		a := asset()
		a.name, a.platform = clean(e.Name), clean(e.Platform)
		p.total = max(p.total, len(p.order))
	case progress.EventAssetProgress:
		asset().percent = e.Percent
	case progress.EventAssetScore:
		asset().score = e.Score
	case progress.EventAssetDone:
		a := asset()
		a.state, a.percent = e.State, 1
		if e.Score != "" {
			a.score = e.Score
		}
		p.total, p.done = max(e.Total, len(p.order)), e.Done
	case progress.EventScanDone:
		p.total, p.done, p.finished = e.Total, e.Done, true
	}
}

// nudgeEvery is how often the stream asks for a new frame at most.
const nudgeEvery = 50 * time.Millisecond

// read reads the stream until it ends, nudging the UI on each change; a
// nudge is dropped when one is already waiting.
func (p *progressState) read(r io.Reader, nudge chan<- tea.Msg) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var e progress.StreamEvent
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		p.apply(e)
		if t := time.Now(); t.Sub(p.lastNudge) >= nudgeEvery || e.Event == progress.EventScanDone {
			p.lastNudge = t
			p.nudge(nudge)
		}
	}
	p.nudge(nudge)                // the last state
	_, _ = io.Copy(io.Discard, r) // never block the child
}

// nudge asks for a frame, unless one is asked for already.
func (p *progressState) nudge(ch chan<- tea.Msg) {
	select {
	case ch <- scanProgressMsg{}:
	default:
	}
}
