// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
)

const streamV1 = `{"seq":1,"time":"t","event":"scan_start","version":1}
{"seq":2,"time":"t","event":"discovered","count":2,"discovered":2}
{"seq":3,"time":"t","event":"asset_added","index":"a","name":"web-1","platform":"ubuntu","num":1}
{"seq":4,"time":"t","event":"asset_added","index":"b","name":"db-1","platform":"debian","num":2}
{"seq":5,"time":"t","event":"asset_progress","index":"b","num":2,"percent":0.5}
{"seq":6,"time":"t","event":"asset_score","index":"a","num":1,"score":"B"}
{"seq":7,"time":"t","event":"asset_done","index":"a","num":1,"state":"completed","score":"B","done":1,"total":2,"duration_ms":10}
not json
`

func readStream(t testing.TB, s string) *progressState {
	t.Helper()
	p := &progressState{}
	p.read(strings.NewReader(s), make(chan tea.Msg, 1))
	return p
}

func TestProgressStream(t *testing.T) {
	s := readStream(t, streamV1).snapshot(100)
	require.True(t, s.ok)
	require.Len(t, s.assets, 2)
	assert.Equal(t, "web-1", s.assets[0].name)
	assert.Equal(t, "completed", s.assets[0].state)
	assert.Equal(t, "B", s.assets[0].score)
	assert.InDelta(t, 0.5, s.assets[1].percent, 0.001)
	assert.InDelta(t, 0.75, s.pct, 0.001, "one done, one half way")
	assert.Equal(t, 1, s.done)

	// a stream of another version is ignored: the spinner shows
	v2 := strings.Replace(streamV1, `"version":1`, `"version":2`, 1)
	assert.False(t, readStream(t, v2).snapshot(100).ok)
	// no stream at all
	assert.False(t, (*progressState)(nil).snapshot(100).ok)
}

// runningScan starts a fake scan whose progress is the stream.
func runningScan(t testing.TB, m *model, stream string) {
	t.Helper()
	m.startScan = func(c command) (*scanRun, error) {
		r := &scanRun{cmd: c, argv: c.argv(), started: time.Now(), msgs: make(chan tea.Msg, 1),
			cancel: func() {}, dir: t.TempDir(), nudge: make(chan tea.Msg, 1)}
		if stream != "" {
			r.prog = readStream(t, stream)
		}
		return r, nil
	}
	// a test that starts one scan after another replaces it
	_, cmd := m.Update(startScanMsg{cmd: command{conn: connector(t, "local")}, replace: true})
	m.Update(cmd())
	toProgress(t, m)
}

// toProgress checks a scan just started runs in the chat, then opens its
// progress screen with the entry's Details ›.
func toProgress(t testing.TB, m *model) {
	t.Helper()
	if m.screen != screenScan {
		require.Equal(t, screenHome, m.screen, "the scan runs in the chat")
		require.Contains(t, ansi.Strip(m.View()), "Details ›")
		m.scanLogAct("scan-details", 0)
	}
	require.Equal(t, screenScan, m.screen)
}

func TestScanScreenProgress(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	runningScan(t, m, streamV1)
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "75% · 1 of 2 assets done")
	assert.Contains(t, view, "✓ web-1  score B")
	assert.Contains(t, view, "◌ db-1")
	assert.Contains(t, view, "50%")
	assert.Contains(t, view, "■ Stop")
	assert.Contains(t, view, "Ask", "the dock stays during a scan")
	assert.Contains(t, view, "ctrl+c stop")

	// without the stream, the spinner and the output
	m, _ = agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	runningScan(t, m, "")
	view = ansi.Strip(m.View())
	assert.Contains(t, view, "scanning…")
	assert.NotContains(t, view, "assets done")
}

func TestScanStop(t *testing.T) {
	for _, how := range []string{"key", "tap"} {
		m, _ := agentModel(t)
		m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
		runningScan(t, m, streamV1)
		stopped := false
		m.scan.cancel = func() { stopped = true }
		if how == "key" {
			m.Update(key("ctrl+c")) // on the scan screen, it stops the scan
		} else {
			m.View()
			m.Update(click(m.scanStop[0].x0, m.scanStop[0].y))
		}
		assert.True(t, stopped, how)
		assert.Equal(t, screenScan, m.screen, "%s: the scan shows what it got to", how)
	}
}

func TestQuitAsksDuringScan(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	runningScan(t, m, streamV1)
	m.screen = screenHome // elsewhere, two ctrl+c quit: they ask first
	m.Update(key("ctrl+c"))
	_, cmd := m.Update(key("ctrl+c"))
	assert.Nil(t, cmd, "the second ctrl+c asks")
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "Quit cnspec? the scan of")
	assert.Contains(t, view, "enter cancel · tab next", "the key help is the question's")
	m.Update(key("esc")) // no keeps it
	assert.False(t, m.quitAsked)
	assert.Nil(t, m.agent.asking())
	m.Update(key("ctrl+c"))
	m.Update(key("ctrl+c"))
	_, cmd = m.Update(key("ctrl+c"))
	require.NotNil(t, cmd)
	assert.IsType(t, tea.QuitMsg{}, cmd())

	// without a scan, the second ctrl+c quits
	m, _ = agentModel(t)
	m.Update(key("ctrl+c"))
	_, cmd = m.Update(key("ctrl+c"))
	require.NotNil(t, cmd)
	assert.IsType(t, tea.QuitMsg{}, cmd())
}

func TestScanFromHome(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	fakeShell(t, m)
	c := connectWith(t, m, "local", nil)
	m.startScan = func(cmd command) (*scanRun, error) {
		return &scanRun{cmd: cmd, argv: cmd.argv(), started: time.Now(), msgs: make(chan tea.Msg, 1),
			cancel: func() {}, dir: t.TempDir(), nudge: make(chan tea.Msg, 1), prog: readStream(t, streamV1)}, nil
	}
	cmd := m.homeAct("home-scan", 0)
	_, cmd = m.Update(cmd())
	m.Update(cmd())
	toProgress(t, m)
	assert.Contains(t, m.escHelp()[0].desc, "back home")
	m.Update(key("esc"))
	require.Equal(t, screenHome, m.screen)
	openMenu(t, m)
	assert.Contains(t, ansi.Strip(m.View()), "Scan running ›")
	m.Update(key("enter"))
	assert.Equal(t, screenScan, m.screen, "enter on Scan running › goes back to the running scan")
	assert.Same(t, c, m.scan.conn)
}

func TestTargetDetails(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	fakeShell(t, m)
	fakeScans(t, m)
	m.shell.details = func(context.Context, *mqlshell.Session) []detail {
		return []detail{{"Platform", "Ubuntu 24.04"}, {"Architecture", "x86_64"}, {"Hostname", "web-1"},
			{"IPs", "10.0.0.5"}, {"Kernel", "6.8.0"}}
	}
	connectWith(t, m, "local", nil)
	scanWith(t, m, "local", nil)
	m.goHome()
	openMenu(t, m)
	view := ansi.Strip(m.View())
	for _, want := range []string{"DETAILS", "Platform      Ubuntu 24.04", "Architecture  x86_64", "Hostname      web-1",
		"IPs           10.0.0.5", "Kernel        6.8.0", "SCANS IN THIS SESSION (1)", "#1  now", "Results ›"} {
		assert.Contains(t, view, want)
	}
	// a tap on a scan opens it
	at := hitNamed(t, m.cmenu.hits, "open-scan")
	_, cmd := m.Update(click(at.x0, at.y))
	drive(m, cmd)
	assert.Equal(t, 1, shownResults(m), "the results open in the pane")
}

func TestIPList(t *testing.T) {
	v := []any{map[string]any{"ips": []any{map[string]any{"ip": "127.0.0.1"}, map[string]any{"ip": "fe80::1"},
		map[string]any{"ip": "10.0.0.5"}, map[string]any{"ip": "10.0.0.5"}}}}
	assert.Equal(t, "10.0.0.5", ipList(v))
}

func TestScanScreenSizes(t *testing.T) {
	for _, sz := range append([][2]int{{140, 45}}, phoneSizes...) {
		m, _ := agentModel(t)
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		runningScan(t, m, streamV1)
		m.View()
		checkStack(t, "scan", m)
	}
}

func TestReplacedScanIsIgnored(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	runningScan(t, m, streamV1)
	old := m.scan
	_, cmd := m.Update(startScanMsg{cmd: command{conn: connector(t, "local")}, replace: true})
	m.Update(cmd())
	require.NotSame(t, old, m.scan)
	m.Update(scanDoneMsg{run: old, err: context.Canceled})
	assert.Nil(t, m.done, "the old scan's end is not the new one's")
	assert.Equal(t, screenScan, m.screen)
}

// A scan of many assets draws the rows that fit and says how many more
// there are; the overall bar counts them all.
func TestScanScreenManyAssets(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	var s strings.Builder
	s.WriteString(`{"seq":1,"time":"t","event":"scan_start","version":1}` + "\n")
	for i := range 500 {
		fmt.Fprintf(&s, `{"seq":%d,"time":"t","event":"asset_added","index":"a%d","name":"host-%03d","platform":"ubuntu","num":%d}`+"\n", i+2, i, i, 500-i)
	}
	s.WriteString(`{"seq":600,"time":"t","event":"asset_done","index":"a499","num":1,"state":"completed","score":"A","done":1,"total":500}` + "\n")
	runningScan(t, m, s.String())
	view := ansi.Strip(m.View())
	fits(t, m.View(), 100, 30)
	assert.Contains(t, view, "0% · 1 of 500 assets done")
	assert.Contains(t, view, "✓ host-499  score A", "sorted by number")
	assert.Regexp(t, `and 4\d\d more assets`, view)
}

// Lines and progress of a replaced scan are dropped, and nothing waits on
// the old run again.
func TestReplacedScanLines(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	runningScan(t, m, streamV1)
	old := m.scan
	runningScan(t, m, streamV1)
	_, cmd := m.Update(scanLineMsg{old, "from the old scan"})
	assert.Nil(t, cmd)
	assert.Empty(t, m.scan.lines)
	_, cmd = m.Update(scanProgressMsg{old})
	assert.Nil(t, cmd)
	_, cmd = m.Update(scanLineMsg{m.scan, "ours"})
	assert.NotNil(t, cmd, "the current run is waited on")
	assert.Equal(t, []string{"ours"}, m.scan.lines)
}
