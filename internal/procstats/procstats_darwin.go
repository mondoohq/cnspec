// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build darwin

package procstats

import (
	"context"
	"runtime"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/process"
)

const fullScanIsCheap = false

// Only calls that gopsutil answers from sysctl and libproc are used here.
// Process.Status, for one, runs ps, which would start a process per sample.

func readAll() (Snapshot, error) {
	ctx := context.Background()
	snap := Snapshot{At: time.Now(), Host: readHost(ctx)}
	pids, err := process.PidsWithContext(ctx)
	if err != nil {
		return snap, err
	}
	for _, pid := range pids {
		if p, ok := readProc(ctx, pid); ok {
			snap.Procs = append(snap.Procs, p)
		}
	}
	return snap, nil
}

func readPids(pids []int) (Snapshot, error) {
	ctx := context.Background()
	snap := Snapshot{At: time.Now(), Host: readHost(ctx)}
	for _, pid := range pids {
		if p, ok := readProc(ctx, int32(pid)); ok {
			snap.Procs = append(snap.Procs, p)
		}
	}
	return snap, nil
}

func readProc(ctx context.Context, pid int32) (Process, bool) {
	proc, err := process.NewProcessWithContext(ctx, pid)
	if err != nil {
		return Process{}, false
	}
	out := Process{Pid: int(pid)}
	if name, err := proc.NameWithContext(ctx); err == nil {
		out.Name = name
	}
	if ppid, err := proc.PpidWithContext(ctx); err == nil {
		out.PPid = int(ppid)
	}
	if created, err := proc.CreateTimeWithContext(ctx); err == nil {
		out.Start = created
	}
	// Another user's processes cannot be read without privileges; they are
	// listed by name with no usage rather than dropped.
	if t, err := proc.TimesWithContext(ctx); err == nil {
		out.CPU = time.Duration((t.User + t.System) * float64(time.Second))
	}
	if m, err := proc.MemoryInfoWithContext(ctx); err == nil {
		out.RSS = m.RSS
	}
	return out, true
}

func readHost(ctx context.Context) Host {
	h := Host{NumCPU: runtime.NumCPU()}
	if ts, err := cpu.TimesWithContext(ctx, false); err == nil && len(ts) == 1 {
		t := ts[0]
		total := t.User + t.System + t.Idle + t.Nice + t.Iowait + t.Irq + t.Softirq + t.Steal
		h.CPUTotal = time.Duration(total * float64(time.Second))
		h.CPUBusy = time.Duration((total - t.Idle - t.Iowait) * float64(time.Second))
		h.HasCPU = total > 0
	}
	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		h.MemTotal = vm.Total
		h.MemAvailable = vm.Available
		h.HasMem = vm.Total > 0
	}
	return h
}
