// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package procstats

import (
	"errors"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const fullScanIsCheap = true

var (
	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procGetSystemTimes       = kernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
)

// bufMu guards buf, which is reused across snapshots: the process table is a
// few hundred kilobytes, and allocating it once a second would put that much
// garbage on the scan's heap every second.
var (
	bufMu sync.Mutex
	buf   []byte
)

const statusInfoLengthMismatch = windows.NTStatus(0xC0000004)

func readAll() (Snapshot, error) {
	snap := Snapshot{At: time.Now(), Host: readHost()}
	procs, err := readProcessTable()
	if err != nil {
		return snap, err
	}
	snap.Procs = procs
	return snap, nil
}

func readPids(pids []int) (Snapshot, error) {
	snap, err := readAll()
	if err != nil {
		return snap, err
	}
	want := make(map[int]bool, len(pids))
	for _, pid := range pids {
		want[pid] = true
	}
	kept := snap.Procs[:0]
	for _, p := range snap.Procs {
		if want[p.Pid] {
			kept = append(kept, p)
		}
	}
	snap.Procs = kept
	return snap, nil
}

// readProcessTable takes one SystemProcessInformation snapshot. It opens no
// handle to any process, so it reads protected processes such as lsass.exe
// without access checks and without the handle access that endpoint
// protection monitors.
func readProcessTable() ([]Process, error) {
	bufMu.Lock()
	defer bufMu.Unlock()
	if len(buf) == 0 {
		buf = make([]byte, 512*1024)
	}
	for attempt := 0; ; attempt++ {
		var needed uint32
		// This wrapper takes an unsafe.Pointer, so the buffer stays visible
		// to the garbage collector up to the syscall, where it becomes a
		// uintptr in the call's own argument list, the pattern the unsafe
		// package documents for syscalls. buf is a heap slice.
		err := windows.NtQuerySystemInformation(windows.SystemProcessInformation, unsafe.Pointer(&buf[0]), uint32(len(buf)), &needed)
		if err == nil {
			break
		}
		if !errors.Is(err, statusInfoLengthMismatch) || attempt >= 4 {
			return nil, err
		}
		size, err := nextTableSize(needed, len(buf))
		if err != nil {
			return nil, err
		}
		buf = make([]byte, size)
	}
	return parseProcessTable(buf), nil
}

// parseProcessTable walks the entries of a SystemProcessInformation buffer.
// Every offset and pointer is checked against the buffer, so a malformed
// table ends the walk rather than reading outside it.
func parseProcessTable(buf []byte) []Process {
	entrySize := int(unsafe.Sizeof(windows.SYSTEM_PROCESS_INFORMATION{}))
	var out []Process
	for off := 0; off >= 0 && off <= len(buf)-entrySize; {
		info := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&buf[off]))
		pid := int(info.UniqueProcessID)
		// PID 0 is the idle process; its time is idle time, not work.
		if pid != 0 {
			out = append(out, Process{
				Pid:     pid,
				PPid:    int(info.InheritedFromUniqueProcessID),
				Name:    imageName(buf, info, pid),
				Start:   info.CreateTime,
				CPU:     filetime100ns(info.UserTime + info.KernelTime),
				RSS:     uint64(info.WorkingSetSize),
				PeakRSS: uint64(info.PeakWorkingSetSize),
			})
		}
		next := uint64(info.NextEntryOffset)
		if next == 0 || next > uint64(len(buf)-off) {
			break
		}
		off += int(next)
	}
	return out
}

// imageName reads a process's image name, which the kernel writes into the
// same buffer after the entry. A name that does not lie inside the buffer is
// not read.
func imageName(buf []byte, info *windows.SYSTEM_PROCESS_INFORMATION, pid int) string {
	n := info.ImageName
	if n.Buffer == nil || n.Length == 0 {
		if pid == 4 {
			return "System"
		}
		return ""
	}
	// Addresses are only compared, never turned back into pointers: the
	// unsafe package's "Pointer to uintptr (but not back)" pattern.
	base := uintptr(unsafe.Pointer(&buf[0]))
	start := uintptr(unsafe.Pointer(n.Buffer))
	if start < base || uint64(start-base)+uint64(n.Length) > uint64(len(buf)) {
		return ""
	}
	return windows.UTF16ToString(unsafe.Slice(n.Buffer, n.Length/2))
}

// filetime100ns converts a count of 100-nanosecond intervals.
func filetime100ns(v int64) time.Duration {
	return time.Duration(v) * 100
}

func fileTime(ft windows.Filetime) int64 {
	return int64(ft.HighDateTime)<<32 | int64(ft.LowDateTime)
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

func readHost() Host {
	h := Host{NumCPU: runtime.NumCPU()}
	var idle, kernel, user windows.Filetime
	if r, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	); r != 0 {
		// Kernel time includes idle time.
		total := fileTime(kernel) + fileTime(user)
		h.CPUTotal = filetime100ns(total)
		h.CPUBusy = filetime100ns(total - fileTime(idle))
		h.HasCPU = total > 0
	}
	ms := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms))); r != 0 {
		h.MemTotal = ms.TotalPhys
		h.MemAvailable = ms.AvailPhys
		h.HasMem = ms.TotalPhys > 0
	}
	return h
}
