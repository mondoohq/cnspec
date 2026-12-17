// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"go.mondoo.com/cnspec/policy/scanstats"
)

// resourceSummary is resources-summary.json: the run's resource use,
// attributed. It answers, in order: how busy was the host; how much of that
// was cnspec and everything it started; which of those processes; and which
// system processes were busy at the same time.
type resourceSummary struct {
	Window    summaryWindow  `json:"window"`
	Host      *summaryHost   `json:"host,omitempty"`
	Cnspec    summaryTree    `json:"cnspec_tree"`
	Breakdown []summaryEntry `json:"cnspec_breakdown"`
	// System processes that work for cnspec's native calls (Windows), with
	// their CPU during the run and during the first seconds of the run.
	System []summaryEntry `json:"system_processes,omitempty"`
	// Other processes, outside cnspec's tree, that used the most CPU.
	Other     []summaryEntry   `json:"other_processes,omitempty"`
	GoRuntime summaryGoRuntime `json:"cnspec_go_runtime"`
	// ProviderWork is what provider processes reported doing: commands run,
	// native reads, fallbacks, by total time.
	ProviderWork []workEntry `json:"provider_work,omitempty"`
	// Queries are the run's query execution times, slowest first.
	Queries *scanstats.QueryTimings `json:"queries,omitempty"`
	Sampler summarySampler          `json:"sampler"`
	// Findings are the summary in sentences, for a reader who opens nothing
	// else.
	Findings []string `json:"findings"`
}

type summaryWindow struct {
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	DurationS float64   `json:"duration_s"`
	Samples   int       `json:"samples"`
}

type summaryHost struct {
	CPUs             int     `json:"cpus,omitempty"`
	CPUBusyS         float64 `json:"cpu_busy_s"`
	CPUCapacityS     float64 `json:"cpu_capacity_s"`
	CPUAvgPct        float64 `json:"cpu_avg_pct"`
	CPUPeakPct       float64 `json:"cpu_peak_pct"`
	MemTotalBytes    uint64  `json:"mem_total_bytes,omitempty"`
	MemUsedPeakBytes uint64  `json:"mem_used_peak_bytes,omitempty"`
}

type summaryTree struct {
	// CPUS is the best total available: the operating system's accounting
	// (Windows job, or cnspec's own cgroup) when there is one, otherwise the
	// sum of what was sampled.
	CPUS      float64 `json:"cpu_s"`
	CPUSource string  `json:"cpu_source"`
	// SampledCPUS is the sum over the sampled processes, kept alongside so
	// the two can be compared; it misses processes shorter than an interval.
	SampledCPUS float64 `json:"sampled_cpu_s"`
	// ShareOfHostBusyPct is cnspec's share of all the CPU the host used.
	ShareOfHostBusyPct float64 `json:"share_of_host_busy_pct,omitempty"`
	// AvgHostPct is cnspec's CPU as a share of the host's whole capacity,
	// averaged over the run: the number a host CPU graph would show.
	AvgHostPct       float64  `json:"avg_host_pct,omitempty"`
	PeakMemoryBytes  uint64   `json:"peak_memory_bytes,omitempty"`
	ProcessesStarted uint32   `json:"processes_started,omitempty"`
	Accounting       string   `json:"accounting,omitempty"`
	Unavailable      []string `json:"unavailable,omitempty"`
}

type summaryEntry struct {
	Role      string   `json:"role,omitempty"`
	Name      string   `json:"name"`
	Parent    string   `json:"parent,omitempty"`
	Services  []string `json:"services,omitempty"`
	CPUS      float64  `json:"cpu_s"`
	Processes int      `json:"processes,omitempty"`
	PeakRSS   uint64   `json:"peak_rss_bytes,omitempty"`
	// AvgHostPct is CPU as a share of the host's capacity over the run.
	AvgHostPct float64 `json:"avg_host_pct,omitempty"`
	Note       string  `json:"note,omitempty"`
	// BaselineHostPct is the same share during the first seconds of the
	// run, while cnspec started up. A system process far above its baseline
	// was likely working for the scan.
	BaselineHostPct *float64 `json:"baseline_host_pct,omitempty"`
}

type summaryGoRuntime struct {
	PeakFootprintBytes uint64 `json:"peak_footprint_bytes,omitempty"`
	PeakGoroutines     int    `json:"peak_goroutines,omitempty"`
}

type summarySampler struct {
	IntervalS float64        `json:"interval_s"`
	CPUS      float64        `json:"cpu_s"`
	Warnings  map[string]int `json:"warnings,omitempty"`
}

func seconds(d time.Duration) float64 {
	return float64(int64(d.Seconds()*1000+0.5)) / 1000
}

// summarize folds the remaining live processes into the aggregates and
// builds the summary. Call it once, after stop.
func (s *resourceSampler) summarize() resourceSummary {
	for key, st := range s.procs {
		s.fold(st, false)
		delete(s.procs, key)
	}

	dur := s.last.Sub(s.started)
	out := resourceSummary{
		Window: summaryWindow{Start: s.started.UTC(), End: s.last.UTC(), DurationS: seconds(dur), Samples: s.ticks},
		GoRuntime: summaryGoRuntime{
			PeakFootprintBytes: s.peakGoFootprint,
			PeakGoroutines:     s.peakGoroutines,
		},
		Sampler: summarySampler{IntervalS: s.cfg.interval.Seconds(), CPUS: seconds(s.cost), Warnings: s.warnings},
	}

	var hostBusy, hostCapacity time.Duration
	if s.hasHost {
		hostBusy = s.prevHost.CPUBusy - s.firstHost.CPUBusy
		hostCapacity = s.prevHost.CPUTotal - s.firstHost.CPUTotal
		out.Host = &summaryHost{
			CPUs:             s.prevHost.NumCPU,
			CPUBusyS:         seconds(hostBusy),
			CPUCapacityS:     seconds(hostCapacity),
			CPUAvgPct:        percent(hostBusy, hostCapacity),
			CPUPeakPct:       s.peakHostPct,
			MemTotalBytes:    s.prevHost.MemTotal,
			MemUsedPeakBytes: s.peakHostMemUsed,
		}
	}
	share := func(d time.Duration) float64 { return percent(d, hostCapacity) }

	// cnspec's tree, by process.
	sampled := s.treeSampled
	var system, other []*aggregate
	for _, a := range s.gone {
		switch a.role {
		case roleCnspec, roleProvider, roleChild, "provider-commands":
			e := summaryEntry{Role: a.role, Name: a.name, Parent: a.parent, CPUS: seconds(a.cpu), PeakRSS: a.peakRSS, AvgHostPct: share(a.cpu)}
			if a.role == roleChild {
				e.Processes = a.processes
				if a.countedInCommands {
					e.Note = "observed while running; also included in the provider's finished commands"
				}
			}
			if a.role == "provider-commands" {
				if a.cpu <= 0 {
					continue
				}
				e.Role = "provider-commands"
				e.Parent = a.name
				e.Name = "finished commands"
			}
			out.Breakdown = append(out.Breakdown, e)
		case roleSystem:
			system = append(system, a)
		default:
			other = append(other, a)
		}
	}
	sort.Slice(out.Breakdown, func(i, j int) bool { return out.Breakdown[i].CPUS > out.Breakdown[j].CPUS })

	tree := summaryTree{SampledCPUS: seconds(sampled), CPUSource: "sampled", CPUS: seconds(sampled)}
	treeCPU := sampled
	switch {
	case s.treeOK && !s.treeLast.Shared:
		treeCPU = s.treeLast.CPU - s.treeFirst.CPU
		tree.CPUS = seconds(treeCPU)
		tree.CPUSource = s.treeLast.Source
		if s.treeLast.HasPeakMemory {
			tree.PeakMemoryBytes = s.treeLast.PeakMemory
		}
		if s.treeLast.HasProcessCounts {
			tree.ProcessesStarted = s.treeLast.TotalProcesses - s.treeFirst.TotalProcesses
		}
		tree.Accounting = s.treeLast.Source
		if s.treeLast.Path != "" {
			tree.Accounting += " " + s.treeLast.Path
		}
	case s.treeOK:
		tree.Unavailable = append(tree.Unavailable, "cgroup "+s.treeLast.Path+" is shared with processes cnspec did not start, so its totals are not cnspec's")
	case s.treeErr != "":
		tree.Unavailable = append(tree.Unavailable, "tree accounting: "+s.treeErr)
	}
	if hostBusy > 0 {
		tree.ShareOfHostBusyPct = percent(treeCPU, hostBusy)
	}
	tree.AvgHostPct = share(treeCPU)
	out.Cnspec = tree

	baselineShare := func(a *aggregate) *float64 {
		if s.baselineHost <= 0 {
			return nil
		}
		v := percent(a.baselineCPU, s.baselineHost)
		return &v
	}
	sort.Slice(system, func(i, j int) bool { return system[i].cpu > system[j].cpu })
	for _, a := range system {
		out.System = append(out.System, summaryEntry{
			Name: a.name, Services: a.services, CPUS: seconds(a.cpu), Processes: a.processes,
			PeakRSS: a.peakRSS, AvgHostPct: share(a.cpu), BaselineHostPct: baselineShare(a),
		})
	}
	// Other processes are aggregated by name: a host can run thousands of
	// short-lived processes of the same program.
	byName := map[string]*aggregate{}
	for _, a := range other {
		k := strings.ToLower(a.name) + "\x00" + strings.ToLower(strings.Join(a.services, ","))
		if b := byName[k]; b != nil {
			b.cpu += a.cpu
			b.processes += a.processes
			b.baselineCPU += a.baselineCPU
			if a.peakRSS > b.peakRSS {
				b.peakRSS = a.peakRSS
			}
			continue
		}
		c := *a
		byName[k] = &c
	}
	var others []*aggregate
	for _, a := range byName {
		if a.cpu > 0 {
			others = append(others, a)
		}
	}
	sort.Slice(others, func(i, j int) bool { return others[i].cpu > others[j].cpu })
	if len(others) > s.cfg.topN {
		others = others[:s.cfg.topN]
	}
	for _, a := range others {
		out.Other = append(out.Other, summaryEntry{
			Name: a.name, Services: a.services, CPUS: seconds(a.cpu), Processes: a.processes,
			PeakRSS: a.peakRSS, AvgHostPct: share(a.cpu), BaselineHostPct: baselineShare(a),
		})
	}

	out.Findings = s.findings(out, treeCPU, hostBusy)
	return out
}

func (s *resourceSampler) findings(sum resourceSummary, treeCPU, hostBusy time.Duration) []string {
	var f []string
	if sum.Host != nil {
		f = append(f, fmt.Sprintf("Over %s the host's CPU averaged %.1f%% and peaked at %.1f%% (%d CPUs).",
			roundDuration(time.Duration(sum.Window.DurationS*float64(time.Second))), sum.Host.CPUAvgPct, sum.Host.CPUPeakPct, sum.Host.CPUs))
	}
	if hostBusy > 0 {
		src := "sampled"
		if sum.Cnspec.CPUSource != "sampled" {
			src = "measured by " + sum.Cnspec.CPUSource
		}
		line := fmt.Sprintf("cnspec and the processes it started used %.1f CPU-seconds (%s): %.1f%% of the host's busy CPU, %.1f%% of its capacity on average.",
			seconds(treeCPU), src, sum.Cnspec.ShareOfHostBusyPct, sum.Cnspec.AvgHostPct)
		if sum.Cnspec.ProcessesStarted > 0 {
			line += fmt.Sprintf(" %d processes were started under it.", sum.Cnspec.ProcessesStarted)
		}
		f = append(f, line)
	}
	// Children whose CPU is already in their provider's finished commands
	// are named inside that entry, so the parts listed add up.
	inCommands := map[string][]string{}
	for _, e := range sum.Breakdown {
		if e.Role == roleChild && e.Note != "" && e.CPUS >= 0.05 {
			inCommands[e.Parent] = append(inCommands[e.Parent], fmt.Sprintf("%s %.1fs", e.Name, e.CPUS))
		}
	}
	var parts []string
	for _, e := range sum.Breakdown {
		if len(parts) == 4 || e.CPUS < 0.05 {
			break
		}
		name := e.Name
		switch e.Role {
		case roleProvider:
			name += " provider"
		case roleChild:
			if e.Note != "" {
				continue
			}
			name = fmt.Sprintf("%s (%s, under %s)", e.Name, plural(e.Processes, "process", "processes"), e.Parent)
		case "provider-commands":
			name = "commands run by the " + e.Parent + " provider"
			if seen := inCommands[e.Parent]; len(seen) > 0 {
				name += " (seen running: " + strings.Join(seen, ", ") + ")"
			}
		}
		parts = append(parts, fmt.Sprintf("%s %.1fs", name, e.CPUS))
	}
	if len(parts) > 0 {
		f = append(f, "Largest parts: "+strings.Join(parts, "; ")+".")
	}
	// The operating system's total includes processes that started and
	// exited between two samples; say how much of the total that was, so
	// the parts above are not read as the whole.
	if sum.Cnspec.CPUSource != "sampled" && treeCPU > 0 {
		unseen := treeCPU - time.Duration(sum.Cnspec.SampledCPUS*float64(time.Second))
		if unseen > time.Second && percent(unseen, treeCPU) >= 15 {
			f = append(f, fmt.Sprintf("%.1f CPU-seconds (%.0f%% of cnspec's total) went to processes that started and exited between samples; the provider command counts below say what ran.",
				seconds(unseen), percent(unseen, treeCPU)))
		}
	}
	for _, e := range sum.System {
		if e.CPUS < 1 || e.BaselineHostPct == nil || e.AvgHostPct < 2**e.BaselineHostPct+1 {
			continue
		}
		name := e.Name
		if len(e.Services) > 0 {
			name += " (" + strings.Join(e.Services, ", ") + ")"
		}
		f = append(f, fmt.Sprintf("%s used %.1f CPU-seconds, %.1f%% of the host on average against %.1f%% while cnspec started: likely %s.",
			name, e.CPUS, e.AvgHostPct, *e.BaselineHostPct, systemWork(e.Name, e.Services)))
	}
	// Processes outside cnspec that used a large share of the busy CPU:
	// the answer when the host was busy and cnspec was not why.
	if hostBusy > 0 {
		var big []string
		for _, e := range sum.Other {
			share := percent(time.Duration(e.CPUS*float64(time.Second)), hostBusy)
			if share < 10 || len(big) == 3 {
				break
			}
			name := e.Name
			if len(e.Services) > 0 {
				name += " (" + strings.Join(e.Services, ", ") + ")"
			}
			d := fmt.Sprintf("%s %.1f CPU-seconds (%.1f%% of the host's busy CPU", name, e.CPUS, share)
			if e.BaselineHostPct != nil {
				d += fmt.Sprintf("; %.1f%% of the host on average, %.1f%% while cnspec started", e.AvgHostPct, *e.BaselineHostPct)
			}
			big = append(big, d+")")
		}
		if len(big) > 0 {
			f = append(f, "Outside cnspec: "+strings.Join(big, "; ")+".")
		}
	}
	for _, u := range sum.Cnspec.Unavailable {
		f = append(f, "Not measured: "+u+".")
	}
	return f
}

// systemWork says what a watched system process does for a scan.
func systemWork(name string, services []string) string {
	for _, svc := range services {
		switch strings.ToLower(svc) {
		case "winmgmt":
			return "answering cnspec's WMI queries"
		case "wuauserv":
			return "answering cnspec's Windows Update queries"
		}
	}
	switch strings.ToLower(name) {
	case "lsass.exe":
		return "answering cnspec's security policy and account queries"
	case "services.exe":
		return "answering cnspec's service queries"
	case "wmiprvse.exe":
		return "answering cnspec's WMI queries"
	case "msmpeng.exe":
		return "Microsoft Defender scanning the PowerShell scripts, processes and files cnspec ran and read"
	case "trustedinstaller.exe", "tiworker.exe":
		return "answering cnspec's queries about installed updates and Windows components"
	}
	return "work done on cnspec's behalf"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func roundDuration(d time.Duration) time.Duration {
	if d > time.Minute {
		return d.Round(time.Second)
	}
	return d.Round(100 * time.Millisecond)
}

// oneLine is the resource line printed next to the bundle path.
func (sum resourceSummary) oneLine() string {
	var b strings.Builder
	fmt.Fprintf(&b, "resource usage: cnspec and its processes used %.1f CPU-seconds", sum.Cnspec.CPUS)
	if sum.Host != nil && sum.Host.CPUBusyS > 0 {
		fmt.Fprintf(&b, " (%.0f%% of host busy CPU; host CPU averaged %.0f%%, peaked at %.0f%%)",
			sum.Cnspec.ShareOfHostBusyPct, sum.Host.CPUAvgPct, sum.Host.CPUPeakPct)
	}
	peak := sum.Cnspec.PeakMemoryBytes
	if peak == 0 {
		for _, e := range sum.Breakdown {
			if e.Role == roleCnspec && e.PeakRSS > peak {
				peak = e.PeakRSS
			}
		}
	}
	if peak > 0 {
		fmt.Fprintf(&b, ", peak memory %s", humanBytes(peak))
	}
	b.WriteString("; see resources-summary.json")
	return b.String()
}

func humanBytes(v uint64) string {
	const unit = 1024
	if v < unit {
		return fmt.Sprintf("%d B", v)
	}
	div, exp := uint64(unit), 0
	for n := v / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(v)/float64(div), "KMGTPE"[exp])
}
