// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package progress

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A file descriptor handed down by a parent process (exec.Cmd.ExtraFiles)
// needs no temp file, and the reader sees EOF when the child exits.
func TestStreamToFileDescriptor(t *testing.T) {
	r, wf, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close() })

	// The stream owns and closes its descriptor, so give it a duplicate; the
	// original stays with wf, which closes it exactly once.
	fd, err := syscall.Dup(int(wf.Fd()))
	require.NoError(t, err)
	require.NoError(t, wf.Close())

	s, err := NewStream(fmt.Sprintf("fd:%d", fd))
	require.NoError(t, err)

	lines := make(chan []StreamEvent, 1)
	go func() {
		var events []StreamEvent
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			var e StreamEvent
			if err := json.Unmarshal(scanner.Bytes(), &e); err == nil {
				events = append(events, e)
			}
		}
		lines <- events
	}()

	s.AddTask("id-1", testAsset("test1", "linux"))
	s.Completed("id-1")
	s.Close() // closes the last write end, so the reader sees EOF

	assert.Equal(t, []string{
		EventScanStart, EventAssetAdded, EventAssetDone, EventScanDone,
	}, eventNames(<-lines))
}

// A descriptor the parent forgot to pass is reported when the stream opens,
// not on the first write.
func TestStreamRejectsClosedFileDescriptor(t *testing.T) {
	r, wf, err := os.Pipe()
	require.NoError(t, err)
	require.NoError(t, r.Close())
	fd, err := syscall.Dup(int(wf.Fd()))
	require.NoError(t, err)
	require.NoError(t, wf.Close())
	require.NoError(t, syscall.Close(fd))

	_, err = NewStream(fmt.Sprintf("fd:%d", fd))
	assert.ErrorContains(t, err, fmt.Sprintf("file descriptor %d is not open", fd))
}

// The stream truncates its file, so a symlink at the path is not followed.
func TestStreamRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	require.NoError(t, os.WriteFile(target, []byte("keep"), 0o600))
	link := filepath.Join(dir, "progress.ndjson")
	require.NoError(t, os.Symlink(target, link))

	_, err := NewStream(link)
	require.ErrorContains(t, err, link)
	content, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "keep", string(content))
}

// /dev/fd holds symlinks to the open files of the process, which a shell passes
// for >(command).
func TestStreamToDevFd(t *testing.T) {
	out, err := os.Create(filepath.Join(t.TempDir(), "out"))
	require.NoError(t, err)
	defer out.Close()

	s, err := NewStream(fmt.Sprintf("/dev/fd/%d", out.Fd()))
	require.NoError(t, err)
	s.Close()
	content, err := os.ReadFile(out.Name())
	require.NoError(t, err)
	assert.Contains(t, string(content), EventScanDone)
}
