// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package procstats

import "time"

// TreeAccounting is the operating system's own total for this process and
// every process started under it, including those that have already exited.
// Sampling cannot see a process that lives less than one interval; this
// accounting can, which is why it is the number to trust for "how much CPU
// did the scan use".
type TreeAccounting struct {
	// Source is "windows-job" or "cgroup".
	Source string
	// Path is the cgroup path (Linux).
	Path string
	// Shared is true when the accounting also covers processes that cnspec
	// did not start, such as the rest of a login session's cgroup. The
	// numbers are then an upper bound, not cnspec's own.
	Shared bool

	CPU    time.Duration
	User   time.Duration
	System time.Duration

	// Process counts (Windows job only).
	TotalProcesses      uint32
	ActiveProcesses     uint32
	TerminatedProcesses uint32
	HasProcessCounts    bool

	PeakMemory    uint64
	HasPeakMemory bool
	// CurrentMemory and MemoryLimit (cgroup only; a limit of "max" is absent).
	CurrentMemory    uint64
	HasCurrentMemory bool
	MemoryLimit      uint64
	HasMemoryLimit   bool

	ReadBytes  uint64
	WriteBytes uint64
	HasIO      bool
}

// TreeTracker follows this process's tree. Assign adds a process that was
// started before the tracker (Windows only; children started afterwards join
// automatically). Read returns the totals so far.
type TreeTracker interface {
	Assign(pid int) error
	Read() (TreeAccounting, error)
	Close() error
}

// StartTreeAccounting starts following this process's tree. It returns
// ErrUnsupported where the platform offers no such accounting, or where using
// it could change how the scan runs (see the Windows implementation).
func StartTreeAccounting() (TreeTracker, error) {
	return startTreeAccounting()
}
