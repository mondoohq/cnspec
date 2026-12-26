// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"go.mondoo.com/cnspec/internal/procstats"
	"go.mondoo.com/cnspec/internal/reportfile"
	"go.mondoo.com/cnspec/policy/scanstats"
	"go.mondoo.com/mql/providers"
)

// The resource sampler answers "where did the CPU and memory go while cnspec
// ran" from outside the scan: it reads the operating system's counters for
// the host, for cnspec, for its providers, for every process they start, and
// for the system processes that do work on their behalf. It writes one
// sample per interval to resources.jsonl and a summary at the end.
//
// It is built to be safe to leave running on a customer's production host:
//   - it reads only published counters and opens no handle to another
//     process (see procstats), and records executable names, never command
//     lines;
//   - every sample is flushed, so a process killed mid-scan leaves the
//     samples up to that moment;
//   - it times itself and backs off when sampling gets expensive, and the
//     summary reports its own CPU use;
//   - a failure or panic inside it is recorded and never reaches the scan.

// samplerConfig holds the tunables; tests shrink them.
type samplerConfig struct {
	interval time.Duration
	// fullEvery is how often, in ticks, every process is read when that is
	// not cheap on this platform (Linux, macOS). In between, only cnspec's
	// own processes are read.
	fullEvery int
	// topEvery is how often, in ticks, the busiest other processes are listed.
	topEvery int
	topN     int
	// After slowAfter samples the interval grows to slowInterval, so a scan
	// that runs for many hours does not grow the file without bound.
	slowAfter    int
	slowInterval time.Duration
	// maxTickCost is the average cost of a sample above which the interval
	// is doubled.
	maxTickCost time.Duration
	// baselineTicks are the first samples, taken while cnspec starts up:
	// other processes' CPU then is their baseline. Scanning can start inside
	// this window, which makes the baseline higher, never lower, so a
	// comparison against it understates cnspec's effect rather than
	// inventing one. A cleaner baseline would mean delaying the scan.
	baselineTicks int
	// watchNames are system processes (lowercase executable names) that do
	// work for cnspec's native calls and are sampled every tick.
	watchNames map[string]bool
	// watchServices are services (lowercase) whose hosting process is
	// sampled every tick, such as the svchost.exe running WMI.
	watchServices map[string]bool
	// servicesEvery is how often, in ticks, service-to-PID mapping is
	// refreshed.
	servicesEvery int
}

func defaultSamplerConfig() samplerConfig {
	return samplerConfig{
		interval:      time.Second,
		fullEvery:     5,
		topEvery:      5,
		topN:          10,
		slowAfter:     3600,
		slowInterval:  5 * time.Second,
		maxTickCost:   50 * time.Millisecond,
		baselineTicks: 3,
		watchNames: map[string]bool{
			"lsass.exe":            true, // LSA: security policy, accounts, audit policy
			"services.exe":         true, // service control manager
			"wmiprvse.exe":         true, // WMI provider host
			"msmpeng.exe":          true, // Microsoft Defender scanning what cnspec reads
			"trustedinstaller.exe": true, // servicing and component store queries
			"tiworker.exe":         true,
		},
		watchServices: map[string]bool{
			"winmgmt":  true, // WMI
			"wuauserv": true, // Windows Update
		},
		servicesEvery: 30,
	}
}

// samplerDeps are the readings the sampler takes; tests replace them.
type samplerDeps struct {
	readAll   func() (procstats.Snapshot, error)
	readPids  func([]int) (procstats.Snapshot, error)
	fullCheap bool
	providers func() []providers.ProviderProcess
	goRuntime func() scanstats.Sample
	services  func() (map[int][]string, error)
	tree      procstats.TreeTracker
	selfPid   int
}

func defaultSamplerDeps(tree procstats.TreeTracker) samplerDeps {
	return samplerDeps{
		readAll:   procstats.ReadAll,
		readPids:  procstats.ReadPids,
		fullCheap: procstats.FullScanIsCheap(),
		providers: providers.RunningProviderProcesses,
		goRuntime: scanstats.ReadSample,
		services:  procstats.ServiceProcesses,
		tree:      tree,
		selfPid:   os.Getpid(),
	}
}

// Roles a process plays in the samples.
const (
	roleCnspec   = "cnspec"
	roleProvider = "provider"
	roleChild    = "child"
	roleSystem   = "system"
	roleOther    = "other"
)

type procKey struct {
	pid   int
	start int64
}

// procState follows one process across samples.
type procState struct {
	name     string
	role     string
	parent   string // for a child: the provider (or cnspec) it runs under
	services []string

	firstCPU, lastCPU time.Duration
	// born is true for a process first seen after the first full scan: it
	// started during the run, so all of its CPU counts, not only what it used
	// after it was first seen.
	born bool

	firstChildrenCPU, lastChildrenCPU time.Duration
	hasChildrenCPU                    bool

	lastRSS, peakRSS uint64
	lastTick         int

	// baselineCPU is the CPU used during the baseline ticks.
	baselineCPU time.Duration
}

func (p *procState) cpu() time.Duration {
	if p.born {
		return p.lastCPU
	}
	return p.lastCPU - p.firstCPU
}

// aggregate folds processes of the same role, parent and name.
type aggregate struct {
	role, parent, name string
	services           []string
	cpu                time.Duration
	processes          int
	peakRSS            uint64
	baselineCPU        time.Duration
	// countedInCommands marks children of a provider whose CPU is also in
	// the provider's finished-commands total.
	countedInCommands bool
}

type resourceSampler struct {
	cfg  samplerConfig
	deps samplerDeps

	file *os.File
	w    *bufio.Writer

	stopCh chan struct{}
	wg     sync.WaitGroup

	// Owned by the sampling goroutine until it exits; read by finish after.
	ticks       int
	interval    time.Duration
	started     time.Time
	last        time.Time
	procs       map[procKey]*procState
	gone        map[string]*aggregate
	providerPid map[int]string
	treePids    map[int]bool
	ownerOf     map[int]string
	servicePids map[int][]string
	topPrev     map[procKey]time.Duration
	topPrevAt   time.Time
	topPrevHost time.Duration

	firstHost, prevHost procstats.Host
	hasHost             bool
	peakHostPct         float64
	peakHostMemUsed     uint64
	baselineHost        time.Duration // host total CPU during baseline ticks
	baselineDone        bool

	peakGoFootprint uint64
	peakGoroutines  int

	treeFirst procstats.TreeAccounting
	treeLast  procstats.TreeAccounting
	treeOK    bool
	treeErr   string

	treeSampled time.Duration
	// final marks the last sample, which reads every process so that every
	// process's CPU covers the same window as the host's.
	final bool

	cost     time.Duration
	warnings map[string]int
}

func newResourceSampler(path string, cfg samplerConfig, deps samplerDeps) (*resourceSampler, error) {
	f, err := reportfile.Create(path)
	if err != nil {
		return nil, err
	}
	return &resourceSampler{
		cfg:         cfg,
		deps:        deps,
		file:        f,
		w:           bufio.NewWriterSize(f, 64*1024),
		stopCh:      make(chan struct{}),
		interval:    cfg.interval,
		procs:       map[procKey]*procState{},
		gone:        map[string]*aggregate{},
		providerPid: map[int]string{},
		treePids:    map[int]bool{},
		warnings:    map[string]int{},
	}, nil
}

// start takes the first sample now, so the run's baseline is the moment the
// bundle started, then samples until stop.
func (s *resourceSampler) start() {
	s.started = time.Now()
	if s.deps.tree != nil {
		if acc, err := s.deps.tree.Read(); err == nil {
			s.treeFirst, s.treeLast, s.treeOK = acc, acc, true
		} else {
			s.treeErr = err.Error()
		}
	}
	s.safeTick()
	s.wg.Add(1)
	go s.loop()
}

func (s *resourceSampler) loop() {
	defer s.wg.Done()
	timer := time.NewTimer(s.interval)
	defer timer.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-timer.C:
			s.safeTick()
			timer.Reset(s.nextInterval())
		}
	}
}

// nextInterval slows sampling down for long runs and when sampling itself
// has become expensive.
func (s *resourceSampler) nextInterval() time.Duration {
	if s.ticks == s.cfg.slowAfter && s.interval < s.cfg.slowInterval {
		s.interval = s.cfg.slowInterval
		s.warn(fmt.Sprintf("sampling every %s after %d samples", s.interval, s.ticks))
	}
	if s.ticks >= 10 && s.cost/time.Duration(s.ticks) > s.cfg.maxTickCost && s.interval < time.Minute {
		s.interval *= 2
		s.warn(fmt.Sprintf("sampling took %s on average; sampling every %s instead", (s.cost / time.Duration(s.ticks)).Round(time.Millisecond), s.interval))
	}
	return s.interval
}

// safeTick takes one sample. A panic in it is recorded and contained: the
// sampler is diagnostics, and must never take the scan down.
func (s *resourceSampler) safeTick() {
	defer func() {
		if r := recover(); r != nil {
			s.warn(fmt.Sprintf("sampler panic: %v\n%s", r, debug.Stack()))
		}
	}()
	t0 := time.Now()
	s.tick()
	s.cost += time.Since(t0)
}

func (s *resourceSampler) warn(msg string) {
	s.warnings[msg]++
}

// stop ends sampling, takes a final sample and closes the file.
func (s *resourceSampler) stop() {
	close(s.stopCh)
	s.wg.Wait()
	s.final = true
	s.safeTick()
	if s.deps.tree != nil && s.treeOK {
		if acc, err := s.deps.tree.Read(); err == nil {
			s.treeLast = acc
		}
	}
	if err := s.w.Flush(); err != nil {
		s.warn("cannot write resources.jsonl: " + err.Error())
	}
	if err := s.file.Close(); err != nil {
		s.warn("cannot close resources.jsonl: " + err.Error())
	}
}

// Line types for resources.jsonl. Percentages are of the whole host — all
// CPUs together — the way Task Manager shows them, so one line reads like the
// customer's own monitoring.
type sampleLine struct {
	T         time.Time      `json:"t"`
	Elapsed   float64        `json:"elapsed_s"`
	Host      *hostLine      `json:"host,omitempty"`
	Cnspec    *procLine      `json:"cnspec,omitempty"`
	Providers []procLine     `json:"providers,omitempty"`
	Children  []procLine     `json:"children,omitempty"`
	System    []procLine     `json:"system,omitempty"`
	Top       []procLine     `json:"top,omitempty"`
	Tree      *treeLine      `json:"tree,omitempty"`
	GoRuntime *goRuntimeLine `json:"go_runtime,omitempty"`
}

type hostLine struct {
	CPUPct        float64 `json:"cpu_pct"`
	MemUsedBytes  uint64  `json:"mem_used_bytes,omitempty"`
	MemTotalBytes uint64  `json:"mem_total_bytes,omitempty"`
}

type procLine struct {
	Name     string   `json:"name"`
	Pid      int      `json:"pid"`
	Parent   string   `json:"parent,omitempty"`
	Services []string `json:"services,omitempty"`
	CPUPct   float64  `json:"cpu_pct"`
	RSSBytes uint64   `json:"rss_bytes"`
	// ReapedChildrenCPUPct is CPU of the process's children that finished
	// during this interval (Linux): commands too short-lived to sample.
	ReapedChildrenCPUPct float64 `json:"reaped_children_cpu_pct,omitempty"`
}

type treeLine struct {
	CPUPct      float64 `json:"cpu_pct"`
	MemoryBytes uint64  `json:"memory_bytes,omitempty"`
	Processes   uint32  `json:"active_processes,omitempty"`
}

type goRuntimeLine struct {
	FootprintBytes uint64 `json:"footprint_bytes"`
	Goroutines     int    `json:"goroutines"`
}

func (s *resourceSampler) tick() {
	now := time.Now()
	tick := s.ticks
	s.ticks++

	s.refreshProviders()
	if s.deps.services != nil && tick%s.cfg.servicesEvery == 0 {
		if m, err := s.deps.services(); err == nil {
			s.servicePids = m
		}
	}

	// The sample closing the baseline reads every process, so every
	// process has a baseline to compare against.
	full := s.deps.fullCheap || tick%s.cfg.fullEvery == 0 || tick == s.cfg.baselineTicks || s.final
	var snap procstats.Snapshot
	var err error
	if full {
		snap, err = s.deps.readAll()
	} else {
		snap, err = s.deps.readPids(s.trackedPids())
	}
	if err != nil {
		s.warn("cannot read processes: " + err.Error())
		if len(snap.Procs) == 0 && !snap.Host.HasCPU {
			return
		}
	}

	line := sampleLine{T: now.UTC(), Elapsed: now.Sub(s.started).Seconds()}

	// Host CPU over this interval is the denominator for every percentage.
	var hostTotalDelta time.Duration
	if snap.Host.HasCPU {
		if !s.hasHost {
			s.firstHost = snap.Host
		} else {
			hostTotalDelta = snap.Host.CPUTotal - s.prevHost.CPUTotal
			if hostTotalDelta > 0 {
				pct := percent(snap.Host.CPUBusy-s.prevHost.CPUBusy, hostTotalDelta)
				if pct > s.peakHostPct {
					s.peakHostPct = pct
				}
				line.Host = &hostLine{CPUPct: pct}
			}
			if tick <= s.cfg.baselineTicks {
				s.baselineHost += hostTotalDelta
			}
		}
		s.prevHost = snap.Host
		s.hasHost = true
	}
	if snap.Host.HasMem {
		used := snap.Host.MemTotal - snap.Host.MemAvailable
		if used > s.peakHostMemUsed {
			s.peakHostMemUsed = used
		}
		if line.Host == nil {
			line.Host = &hostLine{}
		}
		line.Host.MemUsedBytes = used
		line.Host.MemTotalBytes = snap.Host.MemTotal
	}

	if full {
		s.classify(snap.Procs)
	}

	inBaseline := tick > 0 && tick <= s.cfg.baselineTicks
	seen := make(map[procKey]bool, len(snap.Procs))
	for _, p := range snap.Procs {
		key := procKey{p.Pid, p.Start}
		st := s.procs[key]
		if st == nil {
			// Only a full scan admits new processes; a partial read can
			// only return processes already known.
			if !full {
				continue
			}
			st = s.newProcState(p, tick)
			s.procs[key] = st
		}
		seen[key] = true

		delta := p.CPU - st.lastCPU
		if st.born && st.lastTick == tick {
			delta = p.CPU
		}
		if delta < 0 {
			delta = 0
		}
		var childDelta time.Duration
		if p.HasChildrenCPU {
			if !st.hasChildrenCPU {
				st.hasChildrenCPU = true
				// A process started during the run reaped all of its
				// children during the run.
				if !st.born {
					st.firstChildrenCPU = p.ChildrenCPU
				}
				st.lastChildrenCPU = st.firstChildrenCPU
			}
			childDelta = p.ChildrenCPU - st.lastChildrenCPU
			st.lastChildrenCPU = p.ChildrenCPU
		}
		st.lastCPU = p.CPU
		st.lastRSS = p.RSS
		peak := p.RSS
		if p.PeakRSS > peak {
			peak = p.PeakRSS
		}
		if peak > st.peakRSS {
			st.peakRSS = peak
		}
		st.lastTick = tick
		if inBaseline {
			st.baselineCPU += delta
		}

		if st.role == roleOther || hostTotalDelta <= 0 {
			continue
		}
		pl := procLine{
			Name:     st.name,
			Pid:      p.Pid,
			Parent:   st.parent,
			Services: st.services,
			CPUPct:   percent(delta, hostTotalDelta),
			RSSBytes: p.RSS,
		}
		if childDelta > 0 {
			pl.ReapedChildrenCPUPct = percent(childDelta, hostTotalDelta)
		}
		switch st.role {
		case roleCnspec:
			line.Cnspec = &pl
		case roleProvider:
			line.Providers = append(line.Providers, pl)
		case roleChild:
			line.Children = append(line.Children, pl)
		case roleSystem:
			line.System = append(line.System, pl)
		}
	}
	if inBaseline && tick == s.cfg.baselineTicks {
		s.baselineDone = true
	}

	// A full scan is a complete picture: a process missing from it has
	// exited. Fold it into the aggregates so state stays bounded however
	// many short-lived processes the host runs.
	if full {
		for key, st := range s.procs {
			if !seen[key] {
				s.fold(st, true)
				delete(s.procs, key)
			}
		}
		if tick%s.cfg.topEvery == 0 {
			line.Top = s.top(snap, now)
		}
	}

	if rt := s.deps.goRuntime; rt != nil {
		sample := rt()
		if sample.RuntimeBytes > s.peakGoFootprint {
			s.peakGoFootprint = sample.RuntimeBytes
		}
		if sample.Goroutines > s.peakGoroutines {
			s.peakGoroutines = sample.Goroutines
		}
		line.GoRuntime = &goRuntimeLine{FootprintBytes: sample.RuntimeBytes, Goroutines: sample.Goroutines}
	}

	if s.deps.tree != nil && s.treeOK {
		if acc, err := s.deps.tree.Read(); err == nil {
			tl := &treeLine{Processes: acc.ActiveProcesses}
			if hostTotalDelta > 0 {
				tl.CPUPct = percent(acc.CPU-s.treeLast.CPU, hostTotalDelta)
			}
			if acc.HasCurrentMemory {
				tl.MemoryBytes = acc.CurrentMemory
			}
			line.Tree = tl
			s.treeLast = acc
		}
	}

	s.last = now
	s.writeLine(line)
}

func (s *resourceSampler) writeLine(line sampleLine) {
	raw, err := json.Marshal(line)
	if err != nil {
		s.warn("cannot encode sample: " + err.Error())
		return
	}
	// A bufio.Writer keeps its first error and Flush returns it, so the
	// writes are checked there.
	_, _ = s.w.Write(raw)
	_ = s.w.WriteByte('\n')
	// Flushed per line: a process killed mid-scan, by the OOM killer for
	// one, still leaves every sample up to that moment on disk.
	if err := s.w.Flush(); err != nil {
		s.warn("cannot write resources.jsonl: " + err.Error())
	}
}

func (s *resourceSampler) refreshProviders() {
	if s.deps.providers == nil {
		return
	}
	for _, p := range s.deps.providers() {
		s.providerPid[p.Pid] = p.Name
	}
}

// trackedPids are read on every tick: cnspec, its providers, their known
// children, and watched system processes.
func (s *resourceSampler) trackedPids() []int {
	set := map[int]bool{s.deps.selfPid: true}
	for pid := range s.providerPid {
		set[pid] = true
	}
	for pid := range s.treePids {
		set[pid] = true
	}
	for key, st := range s.procs {
		if st.role == roleSystem {
			set[key.pid] = true
		}
	}
	out := make([]int, 0, len(set))
	for pid := range set {
		out = append(out, pid)
	}
	return out
}

// classify recomputes, from a full snapshot, which processes belong to
// cnspec's tree (cnspec, its providers, and everything started under them)
// and which provider each one runs under. A child must have started no
// earlier than its parent, so a PID reused after its parent exited is not
// mistaken for a child.
func (s *resourceSampler) classify(procs []procstats.Process) {
	byPid := make(map[int]procstats.Process, len(procs))
	children := map[int][]int{}
	for _, p := range procs {
		byPid[p.Pid] = p
		if p.PPid != p.Pid {
			children[p.PPid] = append(children[p.PPid], p.Pid)
		}
	}
	// Providers are known by PID alone; forget the ones that are gone.
	for pid := range s.providerPid {
		if _, ok := byPid[pid]; !ok {
			delete(s.providerPid, pid)
		}
	}

	tree := map[int]bool{}
	owner := map[int]string{}
	type item struct {
		pid   int
		owner string
	}
	queue := []item{{s.deps.selfPid, roleCnspec}}
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		if tree[it.pid] {
			continue
		}
		tree[it.pid] = true
		owner[it.pid] = it.owner
		parent := byPid[it.pid]
		for _, c := range children[it.pid] {
			if byPid[c].Start < parent.Start {
				continue
			}
			o := it.owner
			if name, ok := s.providerPid[c]; ok {
				o = name
			}
			queue = append(queue, item{c, o})
		}
	}
	s.treePids = tree
	s.ownerOf = owner

	// Bring known processes up to date: a provider can be first seen as a
	// plain child of cnspec when it starts between two readings.
	for key, st := range s.procs {
		if name, ok := s.providerPid[key.pid]; ok && st.role != roleProvider {
			st.role, st.name, st.parent = roleProvider, name, ""
			continue
		}
		if st.role == roleChild {
			if o, ok := owner[key.pid]; ok {
				st.parent = o
			}
		}
	}
}

func (s *resourceSampler) newProcState(p procstats.Process, tick int) *procState {
	st := &procState{
		name:     p.Name,
		firstCPU: p.CPU,
		lastCPU:  p.CPU,
		// Processes in the first full scan were running before the bundle
		// started; only their CPU from here on counts.
		born:     tick > 0,
		lastTick: tick,
	}
	if st.born {
		st.firstCPU = 0
	}
	switch {
	case p.Pid == s.deps.selfPid:
		st.role = roleCnspec
		st.name = "cnspec"
	case s.providerPid[p.Pid] != "":
		st.role = roleProvider
		st.name = s.providerPid[p.Pid]
	case s.treePids[p.Pid]:
		st.role = roleChild
		st.parent = roleCnspec
		if o := s.ownerOf[p.Pid]; o != "" {
			st.parent = o
		}
	case s.isWatched(p):
		st.role = roleSystem
	default:
		st.role = roleOther
	}
	// Which services a process hosts tells one svchost.exe from another.
	st.services = s.servicePids[p.Pid]
	return st
}

func (s *resourceSampler) isWatched(p procstats.Process) bool {
	if s.cfg.watchNames[strings.ToLower(p.Name)] {
		return true
	}
	for _, svc := range s.servicePids[p.Pid] {
		if s.cfg.watchServices[strings.ToLower(svc)] {
			return true
		}
	}
	return false
}

// top lists the processes outside cnspec's tree that used the most CPU since
// the last listing. It is what shows a busy process nobody thought to watch.
func (s *resourceSampler) top(snap procstats.Snapshot, now time.Time) []procLine {
	cur := make(map[procKey]time.Duration, len(snap.Procs))
	type cand struct {
		p     procstats.Process
		delta time.Duration
	}
	var cands []cand
	for _, p := range snap.Procs {
		key := procKey{p.Pid, p.Start}
		cur[key] = p.CPU
		// cnspec's tree and the watched system processes have their own
		// lists; this one is for everything else.
		if s.treePids[p.Pid] {
			continue
		}
		if st := s.procs[key]; st != nil && st.role == roleSystem {
			continue
		}
		if s.topPrev == nil {
			continue
		}
		prev, ok := s.topPrev[key]
		if !ok {
			// Started since the last listing: all of its CPU is new.
			prev = 0
		}
		if d := p.CPU - prev; d > 0 {
			cands = append(cands, cand{p, d})
		}
	}
	prevAt, prevHost := s.topPrevAt, s.topPrevHost
	s.topPrev, s.topPrevAt, s.topPrevHost = cur, now, snap.Host.CPUTotal
	if prevAt.IsZero() || len(cands) == 0 {
		return nil
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].delta > cands[j].delta })
	if len(cands) > s.cfg.topN {
		cands = cands[:s.cfg.topN]
	}
	// The denominator is the host's CPU capacity over the listing window.
	capacity := snap.Host.CPUTotal - prevHost
	if !snap.Host.HasCPU || capacity <= 0 {
		capacity = time.Duration(float64(now.Sub(prevAt)) * float64(max(snap.Host.NumCPU, 1)))
	}
	out := make([]procLine, 0, len(cands))
	for _, c := range cands {
		out = append(out, procLine{
			Name:     c.p.Name,
			Pid:      c.p.Pid,
			Services: s.servicePids[c.p.Pid],
			CPUPct:   percent(c.delta, capacity),
			RSSBytes: c.p.RSS,
		})
	}
	return out
}

func aggKey(role, parent, name string, services ...string) string {
	return role + "\x00" + parent + "\x00" + strings.ToLower(name) + "\x00" + strings.ToLower(strings.Join(services, ","))
}

// fold adds a process to the aggregates when it exits (exited) or when the
// run ends, and to the tree's sampled CPU total.
//
// Where the platform reports reaped children's CPU (Linux), a provider's
// finished commands are counted through it, in full, instead of through the
// samples taken while they ran: those samples miss whatever a command used
// before it was first seen and after it was last seen, and adding both would
// count the sampled part twice.
func (s *resourceSampler) fold(st *procState, exited bool) {
	k := aggKey(st.role, st.parent, st.name, st.services...)
	a := s.gone[k]
	if a == nil {
		a = &aggregate{role: st.role, parent: st.parent, name: st.name, services: st.services}
		s.gone[k] = a
	}
	a.cpu += st.cpu()
	a.processes++
	a.baselineCPU += st.baselineCPU
	if st.peakRSS > a.peakRSS {
		a.peakRSS = st.peakRSS
	}
	if st.hasChildrenCPU && st.role == roleChild {
		a.countedInCommands = true
	}

	switch st.role {
	case roleCnspec:
		s.treeSampled += st.cpu()
	case roleProvider:
		s.treeSampled += st.cpu()
		if st.hasChildrenCPU {
			reaped := st.lastChildrenCPU - st.firstChildrenCPU
			s.treeSampled += reaped
			ck := aggKey("provider-commands", "", st.name)
			ca := s.gone[ck]
			if ca == nil {
				ca = &aggregate{role: "provider-commands", name: st.name}
				s.gone[ck] = ca
			}
			ca.cpu += reaped
		}
	case roleChild:
		// Where children's CPU is reported (Linux), a provider's command
		// that has exited is in its provider's reaped-children CPU, added
		// above; adding it here as well would count it twice.
		inProviderReaped := exited && st.hasChildrenCPU && st.parent != roleCnspec
		if !inProviderReaped {
			s.treeSampled += st.cpu()
		}
	}
}

func percent(part, whole time.Duration) float64 {
	if whole <= 0 {
		return 0
	}
	v := float64(part) / float64(whole) * 100
	return float64(int64(v*10+0.5)) / 10
}
