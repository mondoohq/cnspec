// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A form gets the last values read; the read itself runs in the
// background, and the next form sees what changed.
func TestPicksCache(t *testing.T) {
	var reads atomic.Int32
	vals := atomic.Value{}
	vals.Store([]string{"prod"})
	release := make(chan struct{})
	p := newPicks(func(src string) []string {
		reads.Add(1)
		if src == "k8s.context" && reads.Load() > 5 {
			<-release // a slow read after the first
		}
		return vals.Load().([]string)
	})
	p.warm()
	assert.Equal(t, []string{"prod"}, p.get("k8s.context"), "the first get waits for the first read")
	vals.Store([]string{"prod", "staging"})
	got := make(chan []string, 1)
	go func() { got <- p.get("k8s.context") }()
	select {
	case v := <-got:
		assert.Equal(t, []string{"prod"}, v, "while it reads again, the last values")
	case <-time.After(time.Second):
		t.Fatal("get waits for a refresh")
	}
	close(release)
	require.Eventually(t, func() bool {
		v := p.get("k8s.context")
		return len(v) == 2
	}, time.Second, time.Millisecond, "the next form sees the new context")
}
