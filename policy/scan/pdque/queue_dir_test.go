// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package pdque

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openTestQueue(t *testing.T, path string) *Queue {
	t.Helper()
	q, err := NewOrOpen("q", path, 10, func() any { return new(testObj) })
	require.NoError(t, err)
	t.Cleanup(func() { _ = q.Close() })
	return q
}

func TestQueueDir_IsOwnerOnly(t *testing.T) {
	// The mode earlier versions could leave behind.
	dir := filepath.Join(t.TempDir(), "queue")
	require.NoError(t, os.Mkdir(dir, 0o755))

	q := openTestQueue(t, dir)
	require.NoError(t, q.Enqueue(&testObj{Name: "a"}))

	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	jobs, err := filepath.Glob(filepath.Join(dir, "*"+jobFileExt))
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	info, err = os.Stat(jobs[0])
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestQueueDir_KeepsJobsOfAnEarlierRun(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "queue")
	first := openTestQueue(t, dir)
	require.NoError(t, first.Enqueue(&testObj{Name: "a"}))
	require.NoError(t, first.Close())

	got, err := openTestQueue(t, dir).Dequeue()
	require.NoError(t, err)
	assert.Equal(t, &testObj{Name: "a"}, got)
}

func TestQueueDir_Refused(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	require.NoError(t, os.Mkdir(target, 0o700))
	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(target, link))
	shared := filepath.Join(root, "shared")
	require.NoError(t, os.Mkdir(shared, 0o700))
	require.NoError(t, os.Chmod(shared, 0o777))
	dirs := []string{link, shared}
	if os.Geteuid() == 0 {
		other := filepath.Join(root, "other")
		require.NoError(t, os.Mkdir(other, 0o755))
		require.NoError(t, os.Chown(other, 12345, 12345))
		dirs = append(dirs, other)
	}
	for _, dir := range dirs {
		_, err := NewOrOpen("q", dir, 10, func() any { return new(testObj) })
		assert.Error(t, err, dir)
	}
}

func TestQueueDir_IsCreatedAgainAfterCleanup(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "queue")
	q := openTestQueue(t, dir)
	require.NoError(t, os.Remove(dir))

	require.NoError(t, q.Enqueue(&testObj{Name: "a"}))
	got, err := q.Dequeue()
	require.NoError(t, err)
	assert.Equal(t, &testObj{Name: "a"}, got)
}

func TestQueueDir_ReplacedWhileOpen(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "queue")
	q := openTestQueue(t, dir)

	// Another queue's directory, with a job in it, takes the place.
	other := filepath.Join(root, "other")
	require.NoError(t, openTestQueue(t, other).Enqueue(&testObj{Name: "other"}))
	require.NoError(t, os.Remove(dir))
	require.NoError(t, os.Symlink(other, dir))

	assert.Error(t, q.Enqueue(&testObj{Name: "a"}))
	_, err := q.Dequeue()
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNoJobs)
	jobs, err := filepath.Glob(filepath.Join(other, "*"+jobFileExt))
	require.NoError(t, err)
	assert.Len(t, jobs, 1, "the other directory stays as it was")
}
