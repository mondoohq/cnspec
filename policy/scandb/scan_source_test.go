// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scandb

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func scanSourceMetadata(t *testing.T, opts ...StoreOption) *UploadFileMetadata {
	t.Helper()
	path := filepath.Join(t.TempDir(), "scan.db")
	w, err := NewSqliteScanDataStore(path, "//assets/a1", opts...)
	require.NoError(t, err)
	_, err = w.Finalize()
	require.NoError(t, err)
	require.NoError(t, w.Close())

	r, err := NewSqliteScanDataStoreReader(path)
	require.NoError(t, err)
	defer r.Close()
	require.NoError(t, r.ValidateFile(), "the added keys must not make the file invalid")
	md, err := r.GetMetadata()
	require.NoError(t, err)
	return md
}

// A file cnspec writes names no source: readers take absence as cnspec.
func TestScanSourceAbsentByDefault(t *testing.T) {
	md := scanSourceMetadata(t)
	assert.Empty(t, md.ScanSource)
	assert.Empty(t, md.IncompleteResources)
}

func TestScanSourceAndIncompleteResourcesRoundTrip(t *testing.T) {
	md := scanSourceMetadata(t, WithScanSource("EXAMPLE_SOURCE"), WithIncompleteResources("example.inventory", "example.other"))
	assert.Equal(t, "EXAMPLE_SOURCE", md.ScanSource)
	assert.Equal(t, []string{"example.inventory", "example.other"}, md.IncompleteResources)
	assert.Equal(t, "//assets/a1", md.AssetMrn)
}

func TestStoreOptionsTravelOnTheContext(t *testing.T) {
	ctx := context.Background()
	assert.Empty(t, StoreOptionsFromContext(ctx))
	assert.Equal(t, ctx, ContextWithStoreOptions(ctx), "no option, no new context")

	ctx = ContextWithStoreOptions(ctx, WithScanSource("EXAMPLE_SOURCE"))
	ctx = ContextWithStoreOptions(ctx, WithIncompleteResources("example.inventory"))
	md := scanSourceMetadata(t, StoreOptionsFromContext(ctx)...)
	assert.Equal(t, "EXAMPLE_SOURCE", md.ScanSource)
	assert.Equal(t, []string{"example.inventory"}, md.IncompleteResources)
}
