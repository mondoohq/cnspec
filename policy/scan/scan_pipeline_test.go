// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql/discovery"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
)

// blockedDispatcher has no free worker slot, so a submitted scan waits until
// its context is cancelled and then ends through the close path, without a
// runtime.
func blockedDispatcher() *scanDispatcher {
	return &scanDispatcher{
		scanSem:  make(chan struct{}),
		connSem:  make(chan struct{}, 4),
		explorer: &discovery.AssetExplorer{},
	}
}

func submitBlocked(d *scanDispatcher, tracked *discovery.TrackedAsset) context.CancelFunc {
	ctx, cancel := context.WithCancel(context.Background())
	d.connSem <- struct{}{}
	d.Submit(ctx, tracked)
	return cancel
}

func waitClosed(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("held scan did not end")
	}
}

// Synthetic: a held node's scan does not count for Wait, which drains a
// subtree's children before the walk recurses, and the node stays open after
// its scan until release.
func TestScanDispatcherHeldScanClosesOnRelease(t *testing.T) {
	d := blockedDispatcher()
	node := &discovery.TrackedAsset{Asset: &inventory.Asset{Name: "host"}}
	done := d.hold(node)
	cancel := submitBlocked(d, node)

	waited := make(chan struct{})
	go func() {
		d.Wait()
		close(waited)
	}()
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("Wait blocked on a held scan")
	}

	cancel()
	waitClosed(t, done)
	require.NotNil(t, node.Asset, "a held node stays open after its scan")

	d.release(node)
	assert.Nil(t, node.Asset, "release closes a node whose scan is over")
}

// Synthetic: released while still scanning, the node closes when its scan
// ends.
func TestScanDispatcherReleasedScanClosesWhenDone(t *testing.T) {
	d := blockedDispatcher()
	node := &discovery.TrackedAsset{Asset: &inventory.Asset{Name: "host"}}
	done := d.hold(node)
	cancel := submitBlocked(d, node)

	d.release(node)
	require.NotNil(t, node.Asset, "release does not close a node still scanning")

	cancel()
	waitClosed(t, done)
	assert.Nil(t, node.Asset)
}

// Synthetic: an asset that is not held closes when its scan ends, and Wait
// waits for it.
func TestScanDispatcherUnheldScanClosesWhenDone(t *testing.T) {
	d := blockedDispatcher()
	child := &discovery.TrackedAsset{Asset: &inventory.Asset{Name: "container"}}
	cancel := submitBlocked(d, child)
	cancel()
	d.Wait()
	assert.Nil(t, child.Asset)
}

func TestNeedsDelayedDiscovery(t *testing.T) {
	assert.True(t, needsDelayedDiscovery(&inventory.Asset{Connections: []*inventory.Config{{DelayDiscovery: true}}}))
	assert.False(t, needsDelayedDiscovery(&inventory.Asset{Connections: []*inventory.Config{{}}}))
	assert.False(t, needsDelayedDiscovery(&inventory.Asset{}))
}
