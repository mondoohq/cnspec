// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/discovery"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/recording"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

// syncOne syncs one connected asset the way an upload scan does, handing over rec.
func syncOne(t *testing.T, runtime *providers.Runtime, rec llx.Recording) {
	t.Helper()
	tracked := &discovery.TrackedAsset{
		Asset: &inventory.Asset{
			Name:        "a",
			PlatformIds: []string{"//platformid/a"},
			Connections: []*inventory.Config{{Type: "mock"}},
		},
		Runtime: runtime,
	}
	services := &policy.Services{PolicyResolver: newActivityRecorder()}
	err := syncBatchWithUpstream(context.Background(), []*discovery.TrackedAsset{tracked}, services,
		"//spaces/s", rec, policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_AD_HOC, nil, nil)
	require.NoError(t, err)
	// The sync matched the asset, so the step that hands over the recording ran.
	require.Equal(t, "//spaces/s/assets/a", tracked.Asset.Mrn)
}

// An sbom connection serves the document's packages from the recording it
// installs on the runtime. An upload scan without --record hands the runtime the
// Null recording; taking it replaced the sbom's, and the SBOM was uploaded with
// no packages (every package query failed with "could not find an rpm database").
func TestSyncKeepsTheRecordingTheConnectionInstalled(t *testing.T) {
	runtime := testutils.LinuxMock().(*providers.Runtime)
	installed := runtime.Recording()

	syncOne(t, runtime, recording.Null{})

	require.NotEqual(t, recording.Null{}, runtime.Recording(),
		"the sync replaced the connection's recording with the Null one")
	assert.Same(t, installed, runtime.Recording())
}

// With --record the scanner's recording is a real one, and the sbom connection's
// recording must survive that too.
func TestSyncKeepsTheConnectionsRecordingWhenRecording(t *testing.T) {
	runtime := testutils.LinuxMock().(*providers.Runtime)
	installed := runtime.Recording()
	rec := recording.NewWithAsset(&inventory.Asset{Name: "a"})

	syncOne(t, runtime, rec)

	assert.Same(t, installed, runtime.Recording())
}

// A runtime that holds no real recording takes the one the scan writes to.
func TestSyncHandsOverARealRecording(t *testing.T) {
	runtime := testutils.LinuxMock().(*providers.Runtime)
	require.NoError(t, runtime.SetRecording(recording.Null{}))
	rec := recording.NewWithAsset(&inventory.Asset{Name: "a"})

	syncOne(t, runtime, rec)

	assert.Same(t, rec, runtime.Recording())
}
