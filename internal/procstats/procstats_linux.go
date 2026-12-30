// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build linux

package procstats

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const fullScanIsCheap = false

// userHZ is the unit of the CPU fields in /proc/<pid>/stat and /proc/stat.
// It is fixed at 100 for user space on every Linux architecture, which is
// also what prometheus/procfs assumes; sysconf(_SC_CLK_TCK) needs cgo.
const userHZ = 100

var procRoot = "/proc"

func ticks(n uint64) time.Duration {
	return time.Duration(n) * time.Second / userHZ
}

func readAll() (Snapshot, error) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{At: time.Now(), Host: readHost()}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if p, ok := readProc(pid, false); ok {
			snap.Procs = append(snap.Procs, p)
		}
	}
	return snap, nil
}

func readPids(pids []int) (Snapshot, error) {
	snap := Snapshot{At: time.Now(), Host: readHost()}
	for _, pid := range pids {
		if p, ok := readProc(pid, true); ok {
			snap.Procs = append(snap.Procs, p)
		}
	}
	return snap, nil
}

// readProc reads /proc/<pid>/stat and, with peak set, the VmHWM line of
// /proc/<pid>/status. A process that exits between the directory listing and
// the read is simply absent.
func readProc(pid int, peak bool) (Process, bool) {
	dir := filepath.Join(procRoot, strconv.Itoa(pid))
	raw, err := os.ReadFile(filepath.Join(dir, "stat"))
	if err != nil {
		return Process{}, false
	}
	p, ok := parseStat(raw)
	if !ok {
		return Process{}, false
	}
	p.Pid = pid
	if peak {
		if status, err := os.ReadFile(filepath.Join(dir, "status")); err == nil {
			p.PeakRSS = parseStatusKB(status, "VmHWM:")
		}
	}
	return p, true
}

var pageSize = uint64(os.Getpagesize())

// parseStat parses /proc/<pid>/stat. The command name is in parentheses and
// may itself contain spaces and parentheses, so fields are counted from the
// last closing parenthesis.
func parseStat(raw []byte) (Process, bool) {
	open := bytes.IndexByte(raw, '(')
	end := bytes.LastIndexByte(raw, ')')
	if open < 0 || end < open {
		return Process{}, false
	}
	name := string(raw[open+1 : end])
	// fields[0] is field 3 (state) in proc(5) numbering.
	fields := strings.Fields(string(raw[end+1:]))
	if len(fields) < 22 {
		return Process{}, false
	}
	num := func(i int) uint64 {
		v, _ := strconv.ParseUint(fields[i-3], 10, 64)
		return v
	}
	ppid, _ := strconv.Atoi(fields[4-3])
	return Process{
		PPid:           ppid,
		Name:           name,
		Start:          int64(num(22)),
		CPU:            ticks(num(14) + num(15)),
		ChildrenCPU:    ticks(num(16) + num(17)),
		HasChildrenCPU: true,
		RSS:            num(24) * pageSize,
	}, true
}

// parseStatusKB returns a "kB" value from /proc/<pid>/status in bytes.
func parseStatusKB(raw []byte, key string) uint64 {
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, key) {
			continue
		}
		f := strings.Fields(strings.TrimPrefix(line, key))
		if len(f) == 0 {
			return 0
		}
		v, err := strconv.ParseUint(f[0], 10, 64)
		if err != nil {
			return 0
		}
		return v * 1024
	}
	return 0
}

func readHost() Host {
	var h Host
	if raw, err := os.ReadFile(filepath.Join(procRoot, "stat")); err == nil {
		h.CPUBusy, h.CPUTotal, h.NumCPU, h.HasCPU = parseProcStat(raw)
	}
	if raw, err := os.ReadFile(filepath.Join(procRoot, "meminfo")); err == nil {
		h.MemTotal = parseStatusKB(raw, "MemTotal:")
		h.MemAvailable = parseStatusKB(raw, "MemAvailable:")
		h.HasMem = h.MemTotal > 0
	}
	return h
}

// parseProcStat reads the aggregate "cpu" line of /proc/stat: user nice
// system idle iowait irq softirq steal guest guest_nice. Busy is everything
// but idle and iowait; guest time is already counted in user and nice.
func parseProcStat(raw []byte) (busy, total time.Duration, numCPU int, ok bool) {
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "cpu") && len(line) > 3 && line[3] >= '0' && line[3] <= '9' {
			numCPU++
			continue
		}
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		f := strings.Fields(line)[1:]
		var vals [8]uint64
		for i := 0; i < len(vals) && i < len(f); i++ {
			vals[i], _ = strconv.ParseUint(f[i], 10, 64)
		}
		var sum uint64
		for _, v := range vals {
			sum += v
		}
		idle := vals[3] + vals[4]
		total = ticks(sum)
		busy = ticks(sum - idle)
		ok = sum > 0
	}
	return busy, total, numCPU, ok
}
