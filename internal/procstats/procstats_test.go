// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package procstats

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func findPid(snap Snapshot, pid int) (Process, bool) {
	for _, p := range snap.Procs {
		if p.Pid == pid {
			return p, true
		}
	}
	return Process{}, false
}

func TestReadPidsSeesThisProcess(t *testing.T) {
	// Burn a little CPU so the counter is non-zero on every platform.
	x := 0
	for i := 0; i < 50_000_000; i++ {
		x += i
	}
	_ = x

	snap, err := ReadPids([]int{os.Getpid()})
	require.NoError(t, err)
	self, ok := findPid(snap, os.Getpid())
	require.True(t, ok)
	assert.NotEmpty(t, self.Name)
	assert.Positive(t, self.RSS)
	assert.Positive(t, self.CPU)
	assert.Equal(t, os.Getppid(), self.PPid)
	assert.True(t, snap.Host.HasCPU)
	assert.True(t, snap.Host.HasMem)
	assert.Greater(t, snap.Host.CPUTotal, snap.Host.CPUBusy)
}

func TestReadAllIncludesThisProcessAndItsParent(t *testing.T) {
	snap, err := ReadAll()
	require.NoError(t, err)
	_, ok := findPid(snap, os.Getpid())
	assert.True(t, ok)
	_, ok = findPid(snap, os.Getppid())
	assert.True(t, ok)
}

func TestReadPidsSkipsMissingProcesses(t *testing.T) {
	snap, err := ReadPids([]int{os.Getpid(), 1 << 30})
	require.NoError(t, err)
	assert.Len(t, snap.Procs, 1)
}
