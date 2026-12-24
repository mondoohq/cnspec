// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy/scandb"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
)

// The scan writes a file of its own, and the output directory gets a copy when
// the scan is over.
func TestOutputDirGetsACopyOfTheScanDatabase(t *testing.T) {
	dir := t.TempDir()
	scanned := ""
	err := withSqliteDataStore(WithOutputDir(context.Background(), dir), "//assets/a1", false, func(store *scandb.SqliteScanDataStore) error {
		during, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.Empty(t, during)
		require.NoError(t, store.WriteAsset(context.Background(), &inventory.Asset{Mrn: "//assets/a1", Name: "web"}))
		scanned, err = store.Finalize()
		return err
	})
	require.NoError(t, err)
	require.NoFileExists(t, scanned)

	saved, err := filepath.Glob(filepath.Join(dir, "*"))
	require.NoError(t, err)
	require.Len(t, saved, 1)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(saved[0])
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
	data, err := os.ReadFile(saved[0])
	require.NoError(t, err)
	require.Contains(t, string(data), "SQLite format 3")
	require.Contains(t, string(data), "//assets/a1")
}
