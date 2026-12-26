// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package privatedir

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	return info.Mode().Perm()
}

func TestEnsure_CreatesOwnerOnlyDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "parent", "dir")
	require.NoError(t, Ensure(dir))
	assert.Equal(t, os.FileMode(0o700), mode(t, dir))
}

func TestEnsure_TightensOwnDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dir")
	require.NoError(t, os.Mkdir(dir, 0o755))
	require.NoError(t, Ensure(dir))
	assert.Equal(t, os.FileMode(0o700), mode(t, dir))
}

func TestEnsure_RefusesSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	require.NoError(t, os.Mkdir(target, 0o755))
	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(target, link))
	assert.ErrorContains(t, Ensure(link), "not a directory")
	assert.Equal(t, os.FileMode(0o755), mode(t, target), "the target stays as it was")
}

func TestEnsure_RefusesDirectoryOfAnotherUser(t *testing.T) {
	// Root owns "/", so any other user can check against it. Root needs a
	// directory that it gave to someone else.
	dir := "/"
	if os.Geteuid() == 0 {
		dir = filepath.Join(t.TempDir(), "dir")
		require.NoError(t, os.Mkdir(dir, 0o755))
		require.NoError(t, os.Chown(dir, 12345, 12345))
	}
	assert.ErrorContains(t, Ensure(dir), "belongs to another user")
}
