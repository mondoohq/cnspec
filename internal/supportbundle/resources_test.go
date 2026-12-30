// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/procstats"
	"go.mondoo.com/cnspec/policy/scanstats"
	"go.mondoo.com/mql/providers"
)

const (
	selfPid = 100
	osPid   = 200
)

// script plays back one snapshot per tick. The host has 2 CPUs and every
// tick is one second, so each tick adds 2s of host capacity.
type script struct {
	tick  int
	steps []step
}

type step struct {
	hostBusy time.Duration // busy CPU in this tick
	procs    []procstats.Process
}

func (sc *script) snapshot() procstats.Snapshot {
	var busy time.Duration
	for i := 0; i <= sc.tick && i < len(sc.steps); i++ {
		busy += sc.steps[i].hostBusy
	}
	st := sc.steps[min(sc.tick, len(sc.steps)-1)]
	return procstats.Snapshot{
		At: time.Now(),
		Host: procstats.Host{
			CPUBusy: busy, CPUTotal: time.Duration(sc.tick+1) * 2 * time.Second,
			HasCPU: true, NumCPU: 2,
			MemTotal: 8 << 30, MemAvailable: 4 << 30, HasMem: true,
		},
		Procs: st.procs,
	}
}

func proc(pid, ppid int, name string, start int64, cpu time.Duration, rss uint64) procstats.Process {
	return procstats.Process{Pid: pid, PPid: ppid, Name: name, Start: start, CPU: cpu, RSS: rss}
}

type fakeTree struct {
	acc []procstats.TreeAccounting
	i   int
}

func (f *fakeTree) Assign(int) error { return nil }
func (f *fakeTree) Read() (procstats.TreeAccounting, error) {
	a := f.acc[min(f.i, len(f.acc)-1)]
	f.i++
	return a, nil
}
func (f *fakeTree) Close() error { return nil }

func newTestSampler(t *testing.T, sc *script, fullCheap bool, tree procstats.TreeTracker) (*resourceSampler, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "resources.jsonl")
	cfg := defaultSamplerConfig()
	cfg.baselineTicks = 2
	cfg.topEvery = 1
	cfg.fullEvery = 2
	deps := samplerDeps{
		readAll: func() (procstats.Snapshot, error) { return sc.snapshot(), nil },
		readPids: func(pids []int) (procstats.Snapshot, error) {
			snap := sc.snapshot()
			want := map[int]bool{}
			for _, p := range pids {
				want[p] = true
			}
			kept := snap.Procs[:0:0]
			for _, p := range snap.Procs {
				if want[p.Pid] {
					kept = append(kept, p)
				}
			}
			snap.Procs = kept
			return snap, nil
		},
		fullCheap: fullCheap,
		providers: func() []providers.ProviderProcess {
			return []providers.ProviderProcess{{Name: "os", Pid: osPid}}
		},
		goRuntime: func() scanstats.Sample { return scanstats.Sample{RuntimeBytes: 50 << 20, Goroutines: 40} },
		services: func() (map[int][]string, error) {
			return map[int][]string{900: {"Winmgmt", "Schedule"}}, nil
		},
		tree:    tree,
		selfPid: selfPid,
	}
	s, err := newResourceSampler(path, cfg, deps)
	require.NoError(t, err)
	// Tests that never call stop() would leave resources.jsonl open, and
	// Windows cannot remove an open file, so the temp dir cleanup fails. This
	// runs before that cleanup (cleanups run last-registered first); a second
	// Close after stop() only returns an error, which is ignored.
	t.Cleanup(func() { _ = s.file.Close() })
	s.started = time.Now()
	return s, path
}

func run(s *resourceSampler, sc *script) {
	for range sc.steps {
		s.safeTick()
		sc.tick++
	}
	s.last = time.Now()
	s.w.Flush()
	s.file.Close()
}

func readLines(t *testing.T, path string) []sampleLine {
	t.Helper()
	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()
	var out []sampleLine
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var l sampleLine
		require.NoError(t, json.Unmarshal(sc.Bytes(), &l), sc.Text())
		out = append(out, l)
	}
	return out
}

// A Windows-like run: every tick reads the whole process table. cnspec's os
// provider runs short PowerShell processes, the WMI host gets busy, and an
// unrelated backup process is busy throughout.
func TestSamplerAttributesWindowsLikeRun(t *testing.T) {
	base := []procstats.Process{
		proc(1, 0, "wininit.exe", 1, 0, 1<<20),
		proc(selfPid, 1, "cnspec.exe", 10, time.Second, 100<<20),
		proc(osPid, selfPid, "mondoo-os.exe", 11, 0, 80<<20),
		proc(600, 1, "lsass.exe", 2, 10*time.Second, 30<<20),
		proc(900, 1, "svchost.exe", 3, 5*time.Second, 20<<20),
		proc(700, 1, "backup.exe", 4, 0, 200<<20),
	}
	at := func(cnspec, osp, lsass, wmi, backup time.Duration, extra ...procstats.Process) []procstats.Process {
		ps := []procstats.Process{
			base[0],
			proc(selfPid, 1, "cnspec.exe", 10, time.Second+cnspec, 100<<20),
			proc(osPid, selfPid, "mondoo-os.exe", 11, osp, 80<<20),
			proc(600, 1, "lsass.exe", 2, 10*time.Second+lsass, 30<<20),
			proc(900, 1, "svchost.exe", 3, 5*time.Second+wmi, 20<<20),
			proc(700, 1, "backup.exe", 4, backup, 200<<20),
		}
		return append(ps, extra...)
	}
	_ = base
	sc := &script{steps: []step{
		// tick 0: the bundle starts; baseline begins.
		{0, at(0, 0, 0, 0, 0)},
		// ticks 1-2: baseline (policies loading). WMI is idle.
		{200 * time.Millisecond, at(100*time.Millisecond, 0, 0, 0, 100*time.Millisecond)},
		{200 * time.Millisecond, at(200*time.Millisecond, 0, 0, 0, 200*time.Millisecond)},
		// ticks 3-5: the scan. PowerShell children come and go.
		{1600 * time.Millisecond, at(300*time.Millisecond, 200*time.Millisecond, 0, 600*time.Millisecond, 400*time.Millisecond,
			proc(3001, osPid, "powershell.exe", 20, 600*time.Millisecond, 60<<20))},
		{1600 * time.Millisecond, at(400*time.Millisecond, 400*time.Millisecond, 0, 1200*time.Millisecond, 600*time.Millisecond,
			proc(3002, osPid, "powershell.exe", 21, 500*time.Millisecond, 60<<20))},
		{800 * time.Millisecond, at(500*time.Millisecond, 500*time.Millisecond, 0, 1500*time.Millisecond, 800*time.Millisecond)},
	}}
	tree := &fakeTree{acc: []procstats.TreeAccounting{
		{Source: "windows-job", CPU: 0, TotalProcesses: 2},
		{Source: "windows-job", CPU: 3 * time.Second, TotalProcesses: 40, HasProcessCounts: true, PeakMemory: 400 << 20, HasPeakMemory: true},
	}}
	s, path := newTestSampler(t, sc, true, tree)
	s.treeFirst, s.treeLast, s.treeOK = procstats.TreeAccounting{Source: "windows-job", TotalProcesses: 2, HasProcessCounts: true}, procstats.TreeAccounting{}, true
	run(s, sc)
	s.treeLast = tree.acc[1]

	lines := readLines(t, path)
	require.Len(t, lines, len(sc.steps))
	l := lines[3]
	require.NotNil(t, l.Host)
	assert.Equal(t, 80.0, l.Host.CPUPct) // 1.6s busy of 2s capacity
	require.NotNil(t, l.Cnspec)
	assert.Equal(t, 5.0, l.Cnspec.CPUPct) // 0.1s of 2s
	require.Len(t, l.Providers, 1)
	assert.Equal(t, "os", l.Providers[0].Name)
	require.Len(t, l.Children, 1)
	assert.Equal(t, "powershell.exe", l.Children[0].Name)
	assert.Equal(t, "os", l.Children[0].Parent)
	assert.Equal(t, 30.0, l.Children[0].CPUPct) // born this tick: all 0.6s counts
	// The WMI service's svchost is watched; the other svchost would not be.
	require.Len(t, l.System, 2)
	names := []string{l.System[0].Name, l.System[1].Name}
	assert.ElementsMatch(t, []string{"lsass.exe", "svchost.exe"}, names)
	// The busy unrelated process shows up in the top list, cnspec does not.
	require.NotEmpty(t, l.Top)
	assert.Equal(t, "backup.exe", l.Top[0].Name)
	for _, tp := range l.Top {
		assert.NotEqual(t, selfPid, tp.Pid)
	}

	sum := s.summarize()
	// The job's total is the one to trust on Windows.
	assert.Equal(t, "windows-job", sum.Cnspec.CPUSource)
	assert.Equal(t, 3.0, sum.Cnspec.CPUS)
	assert.Equal(t, uint32(38), sum.Cnspec.ProcessesStarted)
	// Sampled: cnspec 0.5s + os 0.5s + powershell 0.6s + 0.5s.
	assert.InDelta(t, 2.1, sum.Cnspec.SampledCPUS, 0.001)
	require.NotNil(t, sum.Host)
	assert.InDelta(t, 4.4, sum.Host.CPUBusyS, 0.001)

	var ps *summaryEntry
	for i := range sum.Breakdown {
		if sum.Breakdown[i].Name == "powershell.exe" {
			ps = &sum.Breakdown[i]
		}
	}
	require.NotNil(t, ps)
	assert.Equal(t, 2, ps.Processes)
	assert.InDelta(t, 1.1, ps.CPUS, 0.001)

	var wmi *summaryEntry
	for i := range sum.System {
		if sum.System[i].Name == "svchost.exe" {
			wmi = &sum.System[i]
		}
	}
	require.NotNil(t, wmi)
	assert.Contains(t, wmi.Services, "Winmgmt")
	require.NotNil(t, wmi.BaselineHostPct)
	assert.Equal(t, 0.0, *wmi.BaselineHostPct)
	assert.Greater(t, wmi.AvgHostPct, 2.0)

	require.NotEmpty(t, sum.Other)
	assert.Equal(t, "backup.exe", sum.Other[0].Name)

	joined := strings.Join(sum.Findings, "\n")
	assert.Contains(t, joined, "measured by windows-job")
	assert.Contains(t, joined, "svchost.exe (Winmgmt, Schedule)")
	assert.Contains(t, sum.oneLine(), "3.0 CPU-seconds")
	assert.Contains(t, sum.oneLine(), "400.0 MiB")
}

// A Linux-like run: only every other tick reads every process, and the
// provider's reaped-children counter covers its finished commands. A command
// sampled while it ran must not be counted again through that counter.
func TestSamplerDoesNotDoubleCountReapedCommands(t *testing.T) {
	withKids := func(p procstats.Process, kids time.Duration) procstats.Process {
		p.HasChildrenCPU = true
		p.ChildrenCPU = kids
		return p
	}
	sc := &script{steps: []step{
		{0, []procstats.Process{
			withKids(proc(selfPid, 1, "cnspec", 10, 0, 1), 0),
			withKids(proc(osPid, selfPid, "os", 11, 0, 1), 0),
		}},
		// full scan (tick 1 is partial with fullEvery=2; tick 2 is full)
		{time.Second, []procstats.Process{
			withKids(proc(selfPid, 1, "cnspec", 10, 100*time.Millisecond, 1), 0),
			withKids(proc(osPid, selfPid, "os", 11, 100*time.Millisecond, 1), 0),
		}},
		{time.Second, []procstats.Process{
			withKids(proc(selfPid, 1, "cnspec", 10, 200*time.Millisecond, 1), 0),
			withKids(proc(osPid, selfPid, "os", 11, 200*time.Millisecond, 1), 0),
			withKids(proc(5000, osPid, "rpm", 30, 300*time.Millisecond, 1), 0),
		}},
		// rpm finished, reaped by the provider: 0.5s total.
		{time.Second, []procstats.Process{
			withKids(proc(selfPid, 1, "cnspec", 10, 300*time.Millisecond, 1), 0),
			withKids(proc(osPid, selfPid, "os", 11, 300*time.Millisecond, 1), 500*time.Millisecond),
		}},
		{time.Second, []procstats.Process{
			withKids(proc(selfPid, 1, "cnspec", 10, 400*time.Millisecond, 1), 0),
			withKids(proc(osPid, selfPid, "os", 11, 400*time.Millisecond, 1), 500*time.Millisecond),
		}},
	}}
	s, _ := newTestSampler(t, sc, false, nil)
	run(s, sc)
	sum := s.summarize()
	assert.Equal(t, "sampled", sum.Cnspec.CPUSource)
	// cnspec 0.4 + os 0.4 + rpm 0.5 (through the reaped counter, once).
	assert.InDelta(t, 1.3, sum.Cnspec.CPUS, 0.001)
	var cmds, rpm *summaryEntry
	for i := range sum.Breakdown {
		switch sum.Breakdown[i].Name {
		case "finished commands":
			cmds = &sum.Breakdown[i]
		case "rpm":
			rpm = &sum.Breakdown[i]
		}
	}
	require.NotNil(t, cmds)
	assert.Equal(t, "os", cmds.Parent)
	assert.InDelta(t, 0.5, cmds.CPUS, 0.001)
	require.NotNil(t, rpm)
	assert.NotEmpty(t, rpm.Note)
}

func TestSamplerContainsPanics(t *testing.T) {
	sc := &script{steps: []step{{0, nil}}}
	s, _ := newTestSampler(t, sc, true, nil)
	s.deps.readAll = func() (procstats.Snapshot, error) { panic("boom") }
	assert.NotPanics(t, func() { s.safeTick() })
	require.Len(t, s.warnings, 1)
	for w := range s.warnings {
		assert.Contains(t, w, "sampler panic: boom")
	}
}

func TestSamplerBacksOffWhenExpensive(t *testing.T) {
	sc := &script{steps: []step{{0, nil}}}
	s, _ := newTestSampler(t, sc, true, nil)
	s.ticks = 20
	s.cost = 20 * 200 * time.Millisecond
	assert.Equal(t, 2*time.Second, s.nextInterval())
	assert.NotEmpty(t, s.warnings)
}

// Two busy svchost.exe processes hosting different services are reported
// apart, each with the services it hosts.
func TestSamplerSeparatesSvchostsByService(t *testing.T) {
	at := func(a, b time.Duration) []procstats.Process {
		return []procstats.Process{
			proc(selfPid, 1, "cnspec.exe", 10, 0, 1),
			proc(901, 1, "svchost.exe", 3, a, 1),
			proc(902, 1, "svchost.exe", 3, b, 1),
		}
	}
	sc := &script{steps: []step{
		{0, at(0, 0)},
		{time.Second, at(800*time.Millisecond, 100*time.Millisecond)},
		{time.Second, at(1600*time.Millisecond, 200*time.Millisecond)},
	}}
	s, _ := newTestSampler(t, sc, true, nil)
	s.deps.services = func() (map[int][]string, error) {
		return map[int][]string{901: {"UsoSvc"}, 902: {"BITS"}}, nil
	}
	run(s, sc)
	sum := s.summarize()
	require.Len(t, sum.Other, 2)
	assert.Equal(t, []string{"UsoSvc"}, sum.Other[0].Services)
	assert.InDelta(t, 1.6, sum.Other[0].CPUS, 0.001)
	assert.Equal(t, []string{"BITS"}, sum.Other[1].Services)
	assert.Contains(t, strings.Join(sum.Findings, "\n"), "svchost.exe (UsoSvc) 1.6 CPU-seconds")
}
