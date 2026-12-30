// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"context"
	"os"
	"path/filepath"
	"runtime/pprof"
	"testing"
	"time"

	"github.com/google/pprof/profile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql/providers-sdk/v1/diagnostics"
)

type testSample struct {
	leaf string
	work string
	d    time.Duration
}

// writeTestProfile writes a CPU profile with one sample per entry, each with
// a stack of just its leaf function.
func writeTestProfile(t *testing.T, path string, samples []testSample) {
	t.Helper()
	p := &profile.Profile{
		SampleType:    []*profile.ValueType{{Type: "samples", Unit: "count"}, {Type: "cpu", Unit: "nanoseconds"}},
		PeriodType:    &profile.ValueType{Type: "cpu", Unit: "nanoseconds"},
		Period:        int64(10 * time.Millisecond),
		DurationNanos: int64(20 * time.Second),
	}
	fns := map[string]*profile.Location{}
	for _, s := range samples {
		loc := fns[s.leaf]
		if loc == nil {
			fn := &profile.Function{ID: uint64(len(p.Function) + 1), Name: s.leaf}
			p.Function = append(p.Function, fn)
			loc = &profile.Location{ID: uint64(len(p.Location) + 1), Line: []profile.Line{{Function: fn}}}
			p.Location = append(p.Location, loc)
			fns[s.leaf] = loc
		}
		sample := &profile.Sample{Location: []*profile.Location{loc}, Value: []int64{int64(s.d / (10 * time.Millisecond)), int64(s.d)}}
		if s.work != "" {
			sample.Label = map[string][]string{diagnostics.WorkLabel: {s.work}}
		}
		p.Sample = append(p.Sample, sample)
	}
	f, err := os.Create(path)
	require.NoError(t, err)
	defer f.Close()
	require.NoError(t, p.Write(f))
}

// windowsLikeProfile is the os provider on Windows waiting for PowerShell:
// most samples sit in runtime.cgocall, labeled with the command waited for.
func windowsLikeProfile(t *testing.T, dir string) string {
	path := filepath.Join(dir, "os-4242-cpu.pprof")
	writeTestProfile(t, path, []testSample{
		{"runtime.cgocall", "command/powershell/get-hotfix", 12 * time.Second},
		{"runtime.cgocall", "native/secpol", 3 * time.Second},
		{"runtime.cgocall", "", 4 * time.Second},
		{"go.mondoo.com/mql/providers/os/resources.(*mqlFile).content", "", 600 * time.Millisecond},
		{"encoding/json.(*decodeState).object", "command/powershell/get-hotfix", 400 * time.Millisecond},
	})
	return path
}

func TestReadProfileBreakdownSplitsByWorkAndSystemCalls(t *testing.T) {
	b := readProfileBreakdown(windowsLikeProfile(t, t.TempDir()))
	require.Empty(t, b.Error)
	assert.InDelta(t, 20.0, b.SampledS, 0.001)
	assert.InDelta(t, 20.0, b.DurationS, 0.001)
	assert.InDelta(t, 19.0, b.InSystemCallsS, 0.001)
	assert.InDelta(t, 4.6, b.UnlabeledS, 0.001)
	require.Len(t, b.ByWork, 2)
	assert.Equal(t, workSamples{Work: "command/powershell/get-hotfix", SampledS: 12.4, InSystemCallsS: 12}, b.ByWork[0])
	assert.Equal(t, workSamples{Work: "native/secpol", SampledS: 3, InSystemCallsS: 3}, b.ByWork[1])
}

func TestReadProfileBreakdownReportsUnreadableFiles(t *testing.T) {
	dir := t.TempDir()
	assert.NotEmpty(t, readProfileBreakdown(filepath.Join(dir, "missing.pprof")).Error)
	bad := filepath.Join(dir, "bad.pprof")
	require.NoError(t, os.WriteFile(bad, []byte("not a profile"), 0o644))
	assert.NotEmpty(t, readProfileBreakdown(bad).Error)
}

// A real profile of this process: labeled work shows up under its label.
func TestReadProfileBreakdownOfARealProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "self-cpu.pprof")
	f, err := os.Create(path)
	require.NoError(t, err)
	require.NoError(t, pprof.StartCPUProfile(f))
	spin := func(d time.Duration) {
		x := 0
		for end := time.Now().Add(d); time.Now().Before(end); {
			x++
		}
		_ = x
	}
	pprof.Do(context.Background(), pprof.Labels(diagnostics.WorkLabel, "command/busy"), func(context.Context) {
		spin(400 * time.Millisecond)
	})
	pprof.StopCPUProfile()
	require.NoError(t, f.Close())

	b := readProfileBreakdown(path)
	require.Empty(t, b.Error)
	require.NotEmpty(t, b.ByWork, "a 400ms busy loop is sampled at least once")
	assert.Equal(t, "command/busy", b.ByWork[0].Work)
	// How many samples a busy loop gets depends on the load on the machine
	// running the test; that it is sampled under its label is the point.
	assert.Greater(t, b.ByWork[0].SampledS, 0.0)
}

func TestProfileFindingsNameWhatAWindowsProviderWaitedFor(t *testing.T) {
	b := readProfileBreakdown(windowsLikeProfile(t, t.TempDir()))
	doc := diagnosticsDoc{Processes: []processDiagnostics{{Name: "os", Pid: 4242, Profile: &b}}}
	sum := resourceSummary{Breakdown: []summaryEntry{{Role: roleProvider, Name: "os", CPUS: 1.2}}}

	got := profileFindings(doc, sum)
	require.Len(t, got, 1)
	assert.Contains(t, got[0], "The os provider's CPU profile holds 20.0 s of samples while the process used 1.2 CPU-seconds")
	assert.Contains(t, got[0], "waiting in system calls (19.0 s of samples)")
	assert.Contains(t, got[0], "they were waiting in command/powershell/get-hotfix 12.4s, native/secpol 3.0s")
}

func TestProfileFindingsWithoutWaitingListTheWork(t *testing.T) {
	path := filepath.Join(t.TempDir(), "os-1-cpu.pprof")
	writeTestProfile(t, path, []testSample{
		{"regexp.(*Regexp).doExecute", "command/find", 2 * time.Second},
		{"runtime.mallocgc", "", 1 * time.Second},
	})
	b := readProfileBreakdown(path)
	doc := diagnosticsDoc{Processes: []processDiagnostics{{Name: "os", Pid: 1, Profile: &b}}}
	sum := resourceSummary{Breakdown: []summaryEntry{{Role: roleProvider, Name: "os", CPUS: 3.1}}}

	got := profileFindings(doc, sum)
	require.Len(t, got, 1)
	assert.Equal(t, "The os provider's CPU profile holds 3.0 s of samples; by counted work: command/find 2.0s.", got[0])
}
