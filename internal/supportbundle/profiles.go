// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/pprof/profile"
	"go.mondoo.com/cnspec/internal/reportfile"
	"go.mondoo.com/mql/providers-sdk/v1/diagnostics"
)

// profileBreakdown reads one CPU profile so the bundle can say what its
// samples were spent on without anyone running pprof: how many seconds of
// samples it holds, how many were taken in a system call, and how they split
// over the counted work the process labeled them with (diagnostics.WorkLabel:
// command/<name>, native/<name>).
//
// On Windows the Go profiler samples threads blocked in system calls as well
// as running ones, so a provider waiting for a PowerShell process piles up
// samples in runtime.cgocall that are not CPU it used. The label on those
// samples is what names the command it was waiting for, and the sampled total
// next to the process's measured CPU is what shows how much was waiting.
type profileBreakdown struct {
	File           string  `json:"file"`
	DurationS      float64 `json:"duration_s"`
	SampledS       float64 `json:"sampled_s"`
	InSystemCallsS float64 `json:"in_system_calls_s"`
	// UnlabeledS are samples outside any counted work.
	UnlabeledS float64       `json:"unlabeled_s"`
	ByWork     []workSamples `json:"by_work,omitempty"`
	Error      string        `json:"error,omitempty"`
}

type workSamples struct {
	Work           string  `json:"work"`
	SampledS       float64 `json:"sampled_s"`
	InSystemCallsS float64 `json:"in_system_calls_s"`
}

// systemCallFrame matches the leaf frames of a goroutine in a system call:
// the cgo and Windows system call paths, and the raw system calls of Linux and
// macOS.
var systemCallFrame = regexp.MustCompile(`^(runtime\.(cgocall|asmcgocall|asmstdcall|stdcall\d*|syscall_\w+|syscall\d*|libcCall)|syscall\.\w*[Ss]yscall\w*|internal/runtime/syscall\.\w+|runtime/internal/syscall\.\w+)$`)

// maxWorkEntries bounds the labeled work listed per profile.
const maxWorkEntries = 15

func readProfileBreakdown(path string) profileBreakdown {
	out := profileBreakdown{File: path}
	f, err := os.Open(path)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	defer f.Close()
	p, err := profile.Parse(f)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	idx := -1
	for i, st := range p.SampleType {
		if st.Type == "cpu" && st.Unit == "nanoseconds" {
			idx = i
		}
	}
	if idx < 0 {
		out.Error = "not a CPU profile"
		return out
	}
	out.DurationS = seconds(time.Duration(p.DurationNanos))

	var total, inCalls, unlabeled time.Duration
	type acc struct{ total, inCalls time.Duration }
	byWork := map[string]*acc{}
	for _, s := range p.Sample {
		v := time.Duration(s.Value[idx])
		total += v
		syscall := inSystemCall(s)
		if syscall {
			inCalls += v
		}
		work := ""
		if vals := s.Label[diagnostics.WorkLabel]; len(vals) > 0 {
			work = vals[0]
		}
		if work == "" {
			unlabeled += v
			continue
		}
		a := byWork[work]
		if a == nil {
			a = &acc{}
			byWork[work] = a
		}
		a.total += v
		if syscall {
			a.inCalls += v
		}
	}
	out.SampledS = seconds(total)
	out.InSystemCallsS = seconds(inCalls)
	out.UnlabeledS = seconds(unlabeled)
	for w, a := range byWork {
		out.ByWork = append(out.ByWork, workSamples{Work: w, SampledS: seconds(a.total), InSystemCallsS: seconds(a.inCalls)})
	}
	sort.Slice(out.ByWork, func(i, j int) bool { return out.ByWork[i].SampledS > out.ByWork[j].SampledS })
	if len(out.ByWork) > maxWorkEntries {
		out.ByWork = out.ByWork[:maxWorkEntries]
	}
	return out
}

func inSystemCall(s *profile.Sample) bool {
	if len(s.Location) == 0 || len(s.Location[0].Line) == 0 || s.Location[0].Line[0].Function == nil {
		return false
	}
	return systemCallFrame.MatchString(s.Location[0].Line[0].Function.Name)
}

// cpuProfile returns the CPU profile among a process's profile files.
func cpuProfile(files []string) string {
	for _, f := range files {
		if strings.HasSuffix(f, "-cpu.pprof") {
			return f
		}
	}
	return ""
}

// profilesReadme is written to profiles/ in an extended bundle.
const profilesReadme = `Profiles of cnspec and its provider processes, written by
--collect-extended-support-bundle. Each file name starts with the process's
name and PID, which match providers-diagnostics.json and resources.jsonl.

  <name>-<pid>-cpu.pprof          CPU profile for the whole collection
  <name>-<pid>-heap-peakNN.pprof  heap profile at each new memory high
  <name>-<pid>-heap-final.pprof   heap profile when collection stopped

Samples taken while a provider ran a command or a native Windows read carry
the pprof label mql.work, whose value is the counter name in
providers-diagnostics.json, such as command/powershell/get-hotfix or
native/secpol. providers-diagnostics.json also lists each CPU profile's
samples by that label (profile_breakdown). To see them in pprof:

  go tool pprof -tags <file>                    sample totals per label
  go tool pprof -http=: -tagleaf=mql.work <file> flame graph whose leaves
                                                name the command or read
  go tool pprof -tagfocus=mql.work=powershell -top <file>

On Windows, Go's CPU profiler samples threads blocked in system calls as well
as running ones. A provider waiting for a PowerShell process or a WMI call
shows that wait as samples in runtime.cgocall, so a Windows CPU profile can
hold more seconds of samples than the process used CPU. The process's
measured CPU is in resources-summary.json; the mql.work label on the
runtime.cgocall samples names what the process was waiting for.
`

func writeProfilesReadme(dir string) error {
	if _, err := os.Stat(dir); err != nil {
		return nil
	}
	return reportfile.WriteFile(filepath.Join(dir, "README.txt"), []byte(profilesReadme))
}
