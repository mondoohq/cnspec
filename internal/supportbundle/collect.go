// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/cockroachdb/errors"
	"github.com/rs/zerolog"
	"go.mondoo.com/cnspec/internal/procstats"
	"go.mondoo.com/cnspec/internal/reportfile"
	"go.mondoo.com/cnspec/policy/executor"
	"go.mondoo.com/cnspec/policy/scanstats"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/diagnostics"
	pp "go.mondoo.com/mql/providers-sdk/v1/plugin"
)

// resourceCollection owns everything the bundle measures about resource use:
// the sampler, the tree accounting, the diagnostics of cnspec and of every
// provider process, and the query timings.
type resourceCollection struct {
	extended   bool
	profileDir string
	sampler    *resourceSampler
	tree       procstats.TreeTracker
	warnings   []string
}

// startResourceCollection starts measuring. Nothing in it can fail the
// bundle or the scan: a part that cannot start is recorded and skipped.
func startResourceCollection(dir string, extended bool) (rc *resourceCollection) {
	rc = &resourceCollection{extended: extended}
	defer func() {
		if r := recover(); r != nil {
			rc.warnings = append(rc.warnings, fmt.Sprintf("resource collection could not start: %v", r))
		}
	}()
	if extended {
		rc.profileDir = filepath.Join(dir, "profiles")
	}

	var treeErr string
	if tree, err := procstats.StartTreeAccounting(); err != nil {
		treeErr = err.Error()
	} else {
		rc.tree = tree
		// Providers already running were started before the job existed;
		// everything they start from now on joins it with them.
		for _, p := range providers.RunningProviderProcesses() {
			if err := tree.Assign(p.Pid); err != nil {
				rc.warnings = append(rc.warnings, fmt.Sprintf("cannot add the %s provider (pid %d) to the accounting job: %v", p.Name, p.Pid, err))
			}
		}
	}

	// cnspec's own process: counters for providers built into it and, in an
	// extended bundle, its CPU and heap profiles.
	diagnostics.Start(diagnostics.Options{ProfileDir: rc.profileDir, Name: "cnspec"})
	// Providers log at the level the bundle runs cnspec at (debug, or trace
	// if that was asked for); their output goes to debug.log (see Activate).
	providers.StartProviderDiagnostics(providers.DiagnosticsOptions{
		ProfileDir: rc.profileDir,
		LogLevel:   zerolog.GlobalLevel().String(),
	})
	scanstats.StartQueryTimings()
	if extended {
		executor.SetQueryMemoryLogging(true)
	}

	s, err := newResourceSampler(filepath.Join(dir, "resources.jsonl"), defaultSamplerConfig(), defaultSamplerDeps(rc.tree))
	if err != nil {
		rc.warnings = append(rc.warnings, "cannot sample resources: "+err.Error())
		return rc
	}
	s.treeErr = treeErr
	s.start()
	rc.sampler = s
	return rc
}

// finish stops measuring, writes resources-summary.json and
// providers-diagnostics.json, and returns the line to print with the bundle
// path.
func (rc *resourceCollection) finish(dir string) (line string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("resource collection: %v", r)
		}
	}()
	// The sampler stops first, so stopping the profilers below (which
	// writes files) is not measured as scan work.
	if rc.sampler != nil {
		rc.sampler.stop()
	}
	provs := providers.StopProviderDiagnostics()
	self := diagnostics.Stop()
	queries := scanstats.StopQueryTimings()
	if rc.extended {
		executor.SetQueryMemoryLogging(false)
	}
	if rc.tree != nil {
		defer rc.tree.Close()
	}

	diag := buildDiagnosticsDoc(dir, provs, self, rc.warnings)
	var errs []string
	if err := writeJSON(filepath.Join(dir, "providers-diagnostics.json"), diag); err != nil {
		errs = append(errs, err.Error())
	}
	if rc.profileDir != "" {
		if err := writeProfilesReadme(rc.profileDir); err != nil {
			errs = append(errs, err.Error())
		}
	}

	if rc.sampler != nil {
		sum := rc.sampler.summarize()
		sum.Queries = &queries
		sum.ProviderWork = topWork(diag, 15)
		sum.Findings = append(sum.Findings, workFindings(diag)...)
		sum.Findings = append(sum.Findings, profileFindings(diag, sum)...)
		if q := queryFinding(queries); q != "" {
			sum.Findings = append(sum.Findings, q)
		}
		for _, w := range rc.warnings {
			sum.Findings = append(sum.Findings, "Note: "+w+".")
		}
		if err := writeJSON(filepath.Join(dir, "resources-summary.json"), sum); err != nil {
			errs = append(errs, err.Error())
		}
		line = sum.oneLine()
	}
	if len(errs) > 0 {
		return line, errors.New(strings.Join(errs, "; "))
	}
	return line, nil
}

func writeJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return reportfile.WriteFile(path, raw)
}

// diagnosticsDoc is providers-diagnostics.json.
type diagnosticsDoc struct {
	// Processes holds one entry per provider subprocess, plus one for
	// cnspec's own process (providers built into cnspec count there).
	Processes []processDiagnostics `json:"processes"`
	Warnings  []string             `json:"warnings,omitempty"`
}

type processDiagnostics struct {
	Name     string       `json:"name"`
	ID       string       `json:"id,omitempty"`
	Version  string       `json:"version,omitempty"`
	Pid      int          `json:"pid"`
	Counters []counterDoc `json:"counters,omitempty"`
	Profiles []string     `json:"profiles,omitempty"`
	// Profile breaks the process's CPU profile down by counted work and by
	// system calls (extended bundles only).
	Profile  *profileBreakdown `json:"profile_breakdown,omitempty"`
	Warnings []string          `json:"warnings,omitempty"`
	Error    string            `json:"error,omitempty"`
}

type counterDoc struct {
	Name   string  `json:"name"`
	Count  int64   `json:"count"`
	Errors int64   `json:"errors,omitempty"`
	TotalS float64 `json:"total_s"`
	MaxS   float64 `json:"max_s"`
}

func buildDiagnosticsDoc(dir string, provs []providers.ProviderDiagnostics, self diagnostics.Result, warnings []string) diagnosticsDoc {
	rel := func(paths []string) []string {
		out := make([]string, 0, len(paths))
		for _, p := range paths {
			if r, err := filepath.Rel(dir, p); err == nil && !strings.HasPrefix(r, "..") {
				p = filepath.ToSlash(r)
			}
			out = append(out, p)
		}
		return out
	}
	breakdown := func(paths []string) *profileBreakdown {
		cpu := cpuProfile(paths)
		if cpu == "" {
			return nil
		}
		b := readProfileBreakdown(cpu)
		if r := rel([]string{cpu}); len(r) == 1 {
			b.File = r[0]
		}
		return &b
	}
	doc := diagnosticsDoc{Warnings: warnings}
	for _, p := range provs {
		pd := processDiagnostics{Name: p.Name, ID: p.ID, Version: p.Version, Pid: p.Pid,
			Profiles: rel(p.Profiles), Profile: breakdown(p.Profiles), Warnings: p.Warnings, Error: p.Err}
		for _, c := range p.Counters {
			pd.Counters = append(pd.Counters, counterFromWire(c))
		}
		sortCounters(pd.Counters)
		doc.Processes = append(doc.Processes, pd)
	}
	own := processDiagnostics{Name: "cnspec", Pid: self.Pid, Profiles: rel(self.Profiles), Profile: breakdown(self.Profiles), Warnings: self.Warnings}
	for _, c := range self.Counters {
		own.Counters = append(own.Counters, counterDoc{Name: c.Name, Count: c.Count, Errors: c.Errors,
			TotalS: seconds(c.Total), MaxS: seconds(c.Max)})
	}
	sortCounters(own.Counters)
	doc.Processes = append(doc.Processes, own)
	return doc
}

func counterFromWire(c *pp.DiagnosticsCounter) counterDoc {
	return counterDoc{
		Name:   c.GetName(),
		Count:  c.GetCount(),
		Errors: c.GetErrors(),
		TotalS: float64(c.GetTotalNs()) / 1e9,
		MaxS:   float64(c.GetMaxNs()) / 1e9,
	}
}

func sortCounters(cs []counterDoc) {
	sort.Slice(cs, func(i, j int) bool { return cs[i].TotalS > cs[j].TotalS })
}

// workEntry is one counter in the summary, with the process it came from.
type workEntry struct {
	Process string `json:"process"`
	counterDoc
}

// topWork lists the counters that took the most time across all processes.
func topWork(doc diagnosticsDoc, n int) []workEntry {
	var all []workEntry
	for _, p := range doc.Processes {
		for _, c := range p.Counters {
			all = append(all, workEntry{Process: p.Name, counterDoc: c})
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].TotalS > all[j].TotalS })
	if len(all) > n {
		all = all[:n]
	}
	return all
}

// workFindings puts the provider counters in sentences: how many commands
// each provider ran and how long they took, how many native reads, and how
// many fell back to PowerShell.
func workFindings(doc diagnosticsDoc) []string {
	var out []string
	for _, p := range doc.Processes {
		if p.Error != "" {
			out = append(out, fmt.Sprintf("The %s provider reported no diagnostics: %s.", p.Name, p.Error))
			continue
		}
		var cmds, natives, fallbacks int64
		var cmdTime, nativeTime float64
		var topCmd counterDoc
		for _, c := range p.Counters {
			switch {
			case strings.HasPrefix(c.Name, "command/"):
				cmds += c.Count
				cmdTime += c.TotalS
				if c.TotalS > topCmd.TotalS {
					topCmd = c
				}
			case strings.HasPrefix(c.Name, "native/"):
				natives += c.Count
				nativeTime += c.TotalS
			case strings.HasPrefix(c.Name, "fallback/"):
				fallbacks += c.Count
			}
		}
		if cmds == 0 && natives == 0 && fallbacks == 0 {
			continue
		}
		who := "The " + p.Name + " provider"
		if p.Name == "cnspec" {
			who = "Providers built into cnspec"
		}
		s := fmt.Sprintf("%s ran %s (%.1fs in total)", who, plural(int(cmds), "command", "commands"), cmdTime)
		if topCmd.Count > 0 {
			s += fmt.Sprintf(", most of it %s: %s, %.1fs, longest %.1fs", strings.TrimPrefix(topCmd.Name, "command/"), plural(int(topCmd.Count), "run", "runs"), topCmd.TotalS, topCmd.MaxS)
		}
		if natives > 0 || fallbacks > 0 {
			s += fmt.Sprintf("; it made %d native Windows reads (%.1fs)", natives, nativeTime)
			if fallbacks > 0 {
				s += fmt.Sprintf(", and %d fell back to PowerShell", fallbacks)
			}
		}
		out = append(out, s+".")
	}
	return out
}

// profileFindings say what each CPU profile's samples were spent on. Where a
// profile holds clearly more seconds of samples than its process used CPU,
// the profiler was counting threads that waited in system calls (Windows),
// and the finding names what they waited for.
func profileFindings(doc diagnosticsDoc, sum resourceSummary) []string {
	measured := map[string]float64{}
	for _, e := range sum.Breakdown {
		switch e.Role {
		case roleProvider:
			measured[e.Name] += e.CPUS
		case roleCnspec:
			measured["cnspec"] += e.CPUS
		}
	}
	var out []string
	for _, p := range doc.Processes {
		b := p.Profile
		if b == nil || b.Error != "" || b.SampledS < 0.5 {
			continue
		}
		who := "The " + p.Name + " provider's"
		if p.Name == "cnspec" {
			who = "cnspec's"
		}
		var parts []string
		for i, w := range b.ByWork {
			if i == 4 || w.SampledS < 0.05 {
				break
			}
			parts = append(parts, fmt.Sprintf("%s %.1fs", w.Work, w.SampledS))
		}
		var line string
		cpu, ok := measured[p.Name]
		if ok && b.SampledS > 1.5*cpu+0.5 && b.InSystemCallsS > b.SampledS/2 {
			line = fmt.Sprintf("%s CPU profile holds %.1f s of samples while the process used %.1f CPU-seconds: the profiler also counted threads waiting in system calls (%.1f s of samples)",
				who, b.SampledS, cpu, b.InSystemCallsS)
			if len(parts) > 0 {
				line += "; they were waiting in " + strings.Join(parts, ", ")
			}
		} else if len(parts) > 0 {
			line = fmt.Sprintf("%s CPU profile holds %.1f s of samples; by counted work: %s", who, b.SampledS, strings.Join(parts, ", "))
		} else {
			continue
		}
		out = append(out, line+".")
	}
	return out
}

func queryFinding(q scanstats.QueryTimings) string {
	if q.Count == 0 || len(q.Slowest) == 0 {
		return ""
	}
	top := q.Slowest[0]
	src := top.Source
	if len(src) > 80 {
		src = src[:80] + "…"
	}
	src = strings.Join(strings.Fields(src), " ")
	return fmt.Sprintf("%d queries ran for %.1fs in total; the slowest took %.1fs: %s", q.Count, q.TotalS, top.DurationS, src)
}
