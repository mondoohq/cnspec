// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package procstats

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// jobObjectBasicAndIoAccounting is JOBOBJECT_BASIC_AND_IO_ACCOUNTING_INFORMATION.
type jobObjectBasicAndIoAccounting struct {
	TotalUserTime             int64
	TotalKernelTime           int64
	ThisPeriodTotalUserTime   int64
	ThisPeriodTotalKernelTime int64
	TotalPageFaultCount       uint32
	TotalProcesses            uint32
	ActiveProcesses           uint32
	TotalTerminatedProcesses  uint32
	IoInfo                    windows.IO_COUNTERS
}

type jobTracker struct {
	job windows.Handle
}

// nestedJobsSupported reports whether this Windows version lets a process be
// in more than one job (Windows 8 / Server 2012, version 6.2, and later).
//
// This decides whether the accounting job is safe to use at all. The os
// provider puts every command it runs into a job of its own, so it can kill
// the command's whole tree on cancellation. With cnspec in an accounting job,
// each command is born in that job and the provider's assignment nests its
// job inside it. Without nested jobs that assignment fails, and the provider
// kills the command as it would any command it cannot control: the scan would
// lose every command-backed check. So on older Windows there is no
// accounting job, and the bundle says so.
func nestedJobsSupported() bool {
	v := windows.RtlGetVersion()
	return v.MajorVersion > 6 || (v.MajorVersion == 6 && v.MinorVersion >= 2)
}

func startTreeAccounting() (TreeTracker, error) {
	if !nestedJobsSupported() {
		return nil, errors.New("this Windows version does not support nested jobs, which the accounting job needs")
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	// An accounting-only job: no CPU, memory or process limits, and no
	// kill-on-close, so cnspec exiting changes nothing for the processes in
	// it. BREAKAWAY_OK keeps a child that asks to leave the job
	// (CREATE_BREAKAWAY_FROM_JOB) able to start; without it, such a
	// CreateProcess call would fail with access denied because of us.
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	var pinned runtime.Pinner
	pinned.Pin(&limits)
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	pinned.Unpin()
	if err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		_ = windows.CloseHandle(job)
		return nil, fmt.Errorf("cannot assign cnspec to the accounting job: %w", err)
	}
	return &jobTracker{job: job}, nil
}

// Assign adds a process started before the job existed, such as a provider
// that was already running when the support bundle started.
func (t *jobTracker) Assign(pid int) error {
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	return windows.AssignProcessToJobObject(t.job, h)
}

func (t *jobTracker) Read() (TreeAccounting, error) {
	var acc jobObjectBasicAndIoAccounting
	if err := windows.QueryInformationJobObject(t.job, windows.JobObjectBasicAndIoAccountingInformation,
		uintptr(unsafe.Pointer(&acc)), uint32(unsafe.Sizeof(acc)), nil); err != nil {
		return TreeAccounting{}, err
	}
	out := TreeAccounting{
		Source:              "windows-job",
		User:                filetime100ns(acc.TotalUserTime),
		System:              filetime100ns(acc.TotalKernelTime),
		TotalProcesses:      acc.TotalProcesses,
		ActiveProcesses:     acc.ActiveProcesses,
		TerminatedProcesses: acc.TotalTerminatedProcesses,
		HasProcessCounts:    true,
		ReadBytes:           acc.IoInfo.ReadTransferCount,
		WriteBytes:          acc.IoInfo.WriteTransferCount,
		HasIO:               true,
	}
	out.CPU = out.User + out.System

	var ext windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := windows.QueryInformationJobObject(t.job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&ext)), uint32(unsafe.Sizeof(ext)), nil); err == nil && ext.PeakJobMemoryUsed > 0 {
		out.PeakMemory = uint64(ext.PeakJobMemoryUsed)
		out.HasPeakMemory = true
	}
	return out, nil
}

// Close releases cnspec's handle. The job and its accounting live on until
// the last process in it exits; nothing is killed.
func (t *jobTracker) Close() error {
	return windows.CloseHandle(t.job)
}
