// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reportfile

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writePrivate(t *testing.T, path, content string) {
	t.Helper()
	f, err := CreatePrivate(path)
	require.NoError(t, err)
	_, err = f.WriteString(content)
	require.NoError(t, err)
	require.NoError(t, f.Close())

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, content, string(got))
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
}

// symlink creates a link. Windows allows that only to some accounts, so a test
// is skipped there if it fails; on every other platform it has to work.
func symlink(t *testing.T, target, link string) {
	t.Helper()
	err := os.Symlink(target, link)
	if err != nil && runtime.GOOS == "windows" {
		t.Skip("this account cannot create a symlink: ", err)
	}
	require.NoError(t, err)
}

func TestCreatePrivate_NewFile(t *testing.T) {
	writePrivate(t, filepath.Join(t.TempDir(), "report"), "new")
}

func TestCreatePrivate_TightensExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report")
	require.NoError(t, os.WriteFile(path, []byte("an older and longer report"), 0o600))
	require.NoError(t, os.Chmod(path, 0o666))
	writePrivate(t, path, "new")
}

func TestCreatePrivate_ReplacesFileOfAnotherUser(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() != 0 {
		t.Skip("only root can give a file to another user")
	}
	path := filepath.Join(t.TempDir(), "report")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o600))
	require.NoError(t, os.Chown(path, 12345, 12345))
	reader, err := os.Open(path)
	require.NoError(t, err)
	defer reader.Close()

	writePrivate(t, path, "new")

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.True(t, owned(info))
	buf := make([]byte, 3)
	_, err = reader.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, "old", string(buf), "the other user's file did not get the report")
}

// Covers the replacement for accounts that cannot run the test above.
func TestReplace_LeavesTheOldFileUnchanged(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("an open file cannot be removed")
	}
	path := filepath.Join(t.TempDir(), "report")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o666))
	reader, err := os.Open(path)
	require.NoError(t, err)
	defer reader.Close()

	f, err := replace(path)
	require.NoError(t, err)
	defer f.Close()
	_, err = f.WriteString("new")
	require.NoError(t, err)

	info, err := f.Stat()
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	buf := make([]byte, 3)
	_, err = reader.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, "old", string(buf))
}

func TestCreatePrivate_RefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	require.NoError(t, os.WriteFile(target, []byte("keep"), 0o600))
	link := filepath.Join(dir, "report")
	symlink(t, target, link)
	_, err := CreatePrivate(link)
	assert.Error(t, err)
	got, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "keep", string(got))
}

// The check after the open sees a link as another file, which is what covers a
// platform whose open follows links.
func TestSameFile_RefusesFileThatIsNotAtPath(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	require.NoError(t, os.WriteFile(target, []byte("keep"), 0o600))
	link := filepath.Join(dir, "report")
	symlink(t, target, link)
	f, err := os.OpenFile(link, os.O_WRONLY, 0)
	require.NoError(t, err)
	defer f.Close()
	atLink, err := os.Lstat(link)
	require.NoError(t, err)
	assert.Error(t, sameFile(f, atLink))
	atTarget, err := os.Lstat(target)
	require.NoError(t, err)
	assert.NoError(t, sameFile(f, atTarget))
}

func TestCreatePrivate_Device(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no /dev/null")
	}
	f, err := CreatePrivate("/dev/null")
	require.NoError(t, err)
	require.NoError(t, f.Close())
}
