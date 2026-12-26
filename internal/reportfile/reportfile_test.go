// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package reportfile

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func linkedFile(t *testing.T) (link, target string) {
	t.Helper()
	dir := t.TempDir()
	target = filepath.Join(dir, "target")
	require.NoError(t, os.WriteFile(target, []byte("keep"), 0o644))
	link = filepath.Join(dir, "out")
	require.NoError(t, os.Symlink(target, link))
	return link, target
}

func assertContent(t *testing.T, want, path string) {
	t.Helper()
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, want, string(got))
}

func assertMode(t *testing.T, want os.FileMode, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	require.NoError(t, err)
	assert.Equal(t, want, info.Mode())
}

func TestWriteFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out")
	require.NoError(t, WriteFile(path, []byte("a longer text")))
	require.NoError(t, WriteFile(path, []byte("short")))
	assertContent(t, "short", path)
	assertMode(t, 0o600, path)

	link, target := linkedFile(t)
	assert.Error(t, WriteFile(link, []byte("new")))
	assertContent(t, "keep", target)
}

func TestCreateWithMode_DoesNotFollowSymlink(t *testing.T) {
	link, target := linkedFile(t)
	_, err := CreateWithMode(link, 0o666)
	assert.Error(t, err)
	assertContent(t, "keep", target)
}

func TestCreate_StandardStreams(t *testing.T) {
	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer r.Close()
	defer w.Close()
	name := filepath.Join("/dev/fd", strconv.Itoa(int(w.Fd())))
	if _, err := os.Stat(name); err != nil {
		t.Skip("no /dev/fd on this system")
	}
	require.NoError(t, WriteFile(name, []byte("x")))
	buf := make([]byte, 1)
	_, err = r.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, "x", string(buf))
}

func TestReplace_NeverWritesIntoAnExistingFile(t *testing.T) {
	link, target := linkedFile(t)
	f, err := Replace(link)
	require.NoError(t, err)
	_, err = f.WriteString("new")
	require.NoError(t, err)
	require.NoError(t, f.Close())
	assertContent(t, "keep", target)
	assertContent(t, "new", link)
	assertMode(t, 0o600, link)
}
