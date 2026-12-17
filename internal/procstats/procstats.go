// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package procstats reads CPU and memory counters for the host and its
// processes, for the support bundle's resource samples.
//
// It reads only what the operating system already publishes for every
// process, and never a command line or an environment: a process is known by
// its executable name alone, so a sample cannot carry a secret passed as an
// argument.
//
// Each platform uses the cheapest source that needs no handle to another
// process:
//
//   - Linux reads /proc.
//   - Windows takes one NtQuerySystemInformation snapshot of the whole process
//     table, the call Task Manager uses. Opening a handle to each process
//     instead would also open lsass.exe, which endpoint protection watches,
//     and is far more expensive.
//   - macOS uses gopsutil, which reads libproc and sysctl.
package procstats

import (
	"errors"
	"time"
)

// ErrUnsupported is returned where a reading is not available on this
// platform.
var ErrUnsupported = errors.New("not supported on this platform")

// Process is one process's counters at the moment of a snapshot. The CPU
// counters are cumulative since the process started, so usage over an
// interval is the difference between two snapshots of the same process.
type Process struct {
	Pid  int
	PPid int
	// Name is the executable name, never the command line.
	Name string
	// Start identifies this process together with Pid, so a reused PID is not
	// mistaken for the process that held it before. Its unit is
	// platform-specific; compare it only for equality.
	Start int64
	// CPU is user plus system time.
	CPU time.Duration
	// ChildrenCPU is the CPU of the process's exited children that it has
	// waited for (Linux only). For a provider that runs commands, this is the
	// CPU of every command it has run that has already finished.
	ChildrenCPU    time.Duration
	HasChildrenCPU bool
	// RSS is the resident set (the working set on Windows).
	RSS uint64
	// PeakRSS is the largest RSS the process has had, where the platform
	// keeps it; zero means unknown.
	PeakRSS uint64
}

// Host is the host-wide CPU and memory at the moment of a snapshot. The CPU
// counters are cumulative over all CPUs since boot.
type Host struct {
	CPUBusy  time.Duration
	CPUTotal time.Duration
	HasCPU   bool
	NumCPU   int

	MemTotal     uint64
	MemAvailable uint64
	HasMem       bool
}

// Snapshot is one reading of the host and a set of processes.
type Snapshot struct {
	At    time.Time
	Host  Host
	Procs []Process
}

// FullScanIsCheap reports whether ReadAll costs about the same as ReadPids,
// so a caller can read every process on every sample. True on Windows,
// where one system call returns the whole table; on Linux and macOS reading
// every process means one or more reads per process.
func FullScanIsCheap() bool { return fullScanIsCheap }

// ReadAll reads the host and every process.
func ReadAll() (Snapshot, error) {
	return readAll()
}

// ReadPids reads the host and the given processes. A PID that no longer
// exists is left out.
func ReadPids(pids []int) (Snapshot, error) {
	return readPids(pids)
}
