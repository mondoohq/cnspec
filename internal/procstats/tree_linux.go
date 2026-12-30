// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build linux

package procstats

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var cgroupRoot = "/sys/fs/cgroup"

type cgroupTracker struct {
	path   string
	dir    string
	shared bool
}

// startTreeAccounting reads cnspec's own cgroup v2. It moves no process and
// creates nothing: the cgroup is whatever the service manager, container
// runtime or login session put cnspec in, and the bundle reports which.
func startTreeAccounting() (TreeTracker, error) {
	raw, err := os.ReadFile(filepath.Join(procRoot, "self", "cgroup"))
	if err != nil {
		return nil, err
	}
	path, ok := cgroupV2Path(raw)
	if !ok {
		return nil, errors.New("no cgroup v2 entry for this process")
	}
	dir := filepath.Join(cgroupRoot, filepath.FromSlash(path))
	if _, err := os.Stat(filepath.Join(dir, "cpu.stat")); err != nil {
		return nil, err
	}
	return &cgroupTracker{path: path, dir: dir, shared: cgroupIsShared(path)}, nil
}

// cgroupV2Path returns the unified-hierarchy path from /proc/self/cgroup
// ("0::/system.slice/cnspec.service").
func cgroupV2Path(raw []byte) (string, bool) {
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		if p, ok := strings.CutPrefix(sc.Text(), "0::"); ok {
			return p, true
		}
	}
	return "", false
}

// cgroupIsShared reports whether a cgroup holds processes cnspec did not
// start. A container's own namespace ("/") and a cnspec or mondoo service are
// cnspec's; a login session, a user manager, or any other service (cron,
// sshd) also holds whatever else runs there.
func cgroupIsShared(path string) bool {
	if path == "/" {
		return false
	}
	base := filepath.Base(path)
	if strings.HasSuffix(base, ".service") && (strings.Contains(base, "cnspec") || strings.Contains(base, "mondoo")) {
		return false
	}
	return true
}

func (t *cgroupTracker) Assign(int) error { return nil }

func (t *cgroupTracker) Read() (TreeAccounting, error) {
	raw, err := os.ReadFile(filepath.Join(t.dir, "cpu.stat"))
	if err != nil {
		return TreeAccounting{}, err
	}
	out := TreeAccounting{Source: "cgroup", Path: t.path, Shared: t.shared}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		v, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue
		}
		d := time.Duration(v) * time.Microsecond
		switch f[0] {
		case "usage_usec":
			out.CPU = d
		case "user_usec":
			out.User = d
		case "system_usec":
			out.System = d
		}
	}
	if v, ok := readCgroupUint(t.dir, "memory.peak"); ok {
		out.PeakMemory, out.HasPeakMemory = v, true
	}
	if v, ok := readCgroupUint(t.dir, "memory.current"); ok {
		out.CurrentMemory, out.HasCurrentMemory = v, true
	}
	if v, ok := readCgroupUint(t.dir, "memory.max"); ok {
		out.MemoryLimit, out.HasMemoryLimit = v, true
	}
	return out, nil
}

func (t *cgroupTracker) Close() error { return nil }

// readCgroupUint reads one number from a cgroup file. "max" (no limit) and
// anything unreadable are absent.
func readCgroupUint(dir, name string) (uint64, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return 0, false
	}
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "max" {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 10, 64)
	return v, err == nil
}
