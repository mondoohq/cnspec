// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"slices"
	"sync"

	"go.mondoo.com/cnspec/cli/launcher/forms"
)

// picks keeps what the pickers find on this machine (ssh hosts, kube
// contexts, cloud profiles), so a form opens without reading files on the
// UI goroutine. Every source is read once at startup; each use refreshes it
// in the background, for the next form.
type picks struct {
	read func(source string) []string
	mu   sync.Mutex
	got  map[string]*pickEntry
}

type pickEntry struct {
	vals    []string
	done    bool          // vals were read once
	ready   chan struct{} // closed when done
	loading bool
}

func newPicks(read func(source string) []string) *picks {
	return &picks{read: read, got: map[string]*pickEntry{}}
}

// warm reads every source in the background.
func (p *picks) warm() {
	for _, s := range forms.Sources {
		p.load(s)
	}
}

// load reads source in the background, unless a read runs already.
func (p *picks) load(source string) *pickEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.got[source]
	if e == nil {
		e = &pickEntry{ready: make(chan struct{})}
		p.got[source] = e
	}
	if e.loading {
		return e
	}
	e.loading = true
	go func() {
		vals := p.read(source)
		p.mu.Lock()
		defer p.mu.Unlock()
		e.vals, e.loading = vals, false
		if !e.done {
			e.done = true
			close(e.ready)
		}
	}()
	return e
}

// get is what source found last; only a source never read yet waits for
// its first read.
func (p *picks) get(source string) []string {
	e := p.load(source) // the next form's values
	<-e.ready
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(e.vals)
}
