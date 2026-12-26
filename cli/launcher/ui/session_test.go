// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/reporter"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

const secret = "hunter2-not-for-disk"

// emptyDirs points home, the config and state directories and the temp
// directory at empty directories, to check later that they stay empty.
func emptyDirs(t *testing.T) []string {
	var dirs []string
	for _, env := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "TMPDIR"} {
		d := t.TempDir()
		t.Setenv(env, d)
		dirs = append(dirs, d)
	}
	return dirs
}

// fakeScans makes scans write the report where a real scan does, in its
// own temporary directory.
func fakeScans(t *testing.T, m *model) {
	m.startScan = func(c command) (*scanRun, error) {
		dir, err := os.MkdirTemp("", "cnspec-ui-")
		require.NoError(t, err)
		return &scanRun{cmd: c, argv: c.argv(), started: time.Now(), msgs: make(chan tea.Msg, 1), cancel: func() {}, dir: dir}, nil
	}
}

// scanWith fills in a connector's form and runs the scan to its end.
func scanWith(t *testing.T, m *model, conn string, values map[string]string) {
	t.Helper()
	m.Update(openFormMsg{conn: connector(t, conn)})
	m.form.prefill(values)
	cmd, err := m.form.command()
	require.NoError(t, err)
	_, next := m.Update(startScanMsg{cmd: cmd})
	m.Update(next()) // scanStartedMsg; its output never comes
	require.Equal(t, screenHome, m.screen, "the scan runs in the chat")
	endScan(t, m, doneWith(t, writeReport(t, m)))
	require.Equal(t, screenHome, m.screen)
	require.Contains(t, ansi.Strip(m.View()), "Details ›", "its step in the chat")
	open := m.homeAct("open-scan", m.scans[len(m.scans)-1].ID)
	require.NotNil(t, open)
	m.Update(open())
	require.Equal(t, m.scans[len(m.scans)-1].ID, shownResults(m), "Results › opens the pane on it")
	_, err = os.Stat(m.scan.dir)
	assert.True(t, os.IsNotExist(err), "the scan's files are gone once its results are in memory")
}

func TestSessionScans(t *testing.T) {
	dirs := emptyDirs(t)
	m, _ := agentModel(t)
	fakeScans(t, m)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	assert.NotContains(t, ansi.Strip(m.View()), "SCANS IN THIS SESSION", "no scans, no list")

	scanWith(t, m, "local", nil)
	scanWith(t, m, "ssh", map[string]string{"user@host": "admin@box", "password": secret})
	require.Len(t, m.scans, 2)
	assert.Equal(t, 1, m.scans[0].ID)
	assert.Equal(t, 2, m.scans[1].ID)
	assert.Contains(t, m.scans[1].Target, "admin@box")
	assert.Equal(t, 2, m.shownScan)

	// nothing kept holds the secret, and nothing was written
	for _, s := range m.scans {
		assert.NotContains(t, fmt.Sprintf("%v %v %v", s.Target, s.values, s.Connector), secret)
	}
	b, err := json.Marshal(m.agent.host.Scans())
	require.NoError(t, err)
	assert.NotContains(t, string(b), secret)
	for _, d := range dirs {
		entries, err := os.ReadDir(d)
		require.NoError(t, err)
		var kept []string
		for _, e := range entries {
			// the agent bridge's socket, while the session runs; it holds
			// no results and goes when the session ends
			if !strings.HasPrefix(e.Name(), "cnspec-agent-mcp-") {
				kept = append(kept, e.Name())
			}
		}
		assert.Empty(t, kept, "%s stays empty", d)
	}

	// home lists them, newest first
	for i := 0; i < 4 && m.screen != screenHome; i++ {
		m.Update(key("esc")) // up the results, then home
	}
	require.Equal(t, screenHome, m.screen)
	view := ansi.Strip(m.View())
	assert.NotContains(t, view, "SCANS IN THIS SESSION", "the chat keeps the conversation")
	m.clearChat()
	view = ansi.Strip(m.View())
	assert.Contains(t, view, "SCANS IN THIS SESSION (2)", "an empty chat lists them")
	first, older := strings.Index(view, "#2 "), strings.Index(view, "#1 ")
	assert.True(t, first >= 0 && older > first, "newest first")
	assert.Contains(t, view, "now · grade F (0) · 2 failed")
	for _, sz := range phoneSizes {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		checkStack(t, "home with scans", m)
	}
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})

	// a tap opens the older one, as after its scan; esc returns home
	x, y := find(t, m.View(), "#1 ")
	_, cmd := m.Update(click(x, y))
	drive(m, cmd)
	require.Equal(t, 1, shownResults(m))
	assert.Equal(t, 1, m.shownScan)
	m.Update(key("esc"))
	assert.Nil(t, m.details)
	assert.Equal(t, screenHome, m.screen)
}

// The end of a scan does not bring back a connection the user closed while it
// ran, nor move MQL off the target they went to.
func TestScanEndKeepsTheConnections(t *testing.T) {
	m, _ := agentModel(t)
	fakeShell(t, m)
	fakeScans(t, m)
	other := m.setTarget(command{conn: connector(t, "local")})
	c := connectWith(t, m, "ssh", map[string]string{"user@host": "admin@box", "password": secret})
	_, next := m.Update(startScanMsg{cmd: c.cmd})
	m.Update(next())
	require.Same(t, c, m.scan.conn)

	m.shell.active = other
	report := writeReport(t, m)
	m.Update(doneWith(t, report))
	assert.Same(t, other, m.shell.active)
	assert.Equal(t, c.id, m.scans[0].connID)

	_, next = m.Update(startScanMsg{cmd: c.cmd})
	m.Update(next())
	report = writeReport(t, m)
	m.Update(disconnectMsg{c})
	m.Update(doneWith(t, report))
	require.Len(t, m.scans, 2, "its results are there")
	assert.Zero(t, m.scans[1].connID)
	assert.Equal(t, []*connection{other}, m.shell.conns)
	assert.Same(t, other, m.shell.active)
}

func TestRescan(t *testing.T) {
	m, _ := agentModel(t)
	fakeScans(t, m)
	scanWith(t, m, "ssh", map[string]string{"user@host": "admin@box", "password": secret, "sudo": "true"})
	help, _ := footerLine(m.View())
	assert.Contains(t, help, "r scan again")

	_, cmd := m.Update(key("r"))
	drive(m, cmd)
	require.Equal(t, screenForm, m.screen)
	values := map[string]string{}
	for i, fd := range m.form.fields {
		values[fd.Label] = m.form.values[i]
	}
	assert.Equal(t, "admin@box", values["user@host"])
	assert.Equal(t, "true", values["sudo"])
	assert.Empty(t, values["password"], "the user types secrets again")
}

func TestReportIsNotASessionScan(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	m, _ := agentModel(t)
	m.showResults(coll) // --report
	assert.Empty(t, m.scans)
	assert.Empty(t, m.agent.host.Scans())
	assert.Equal(t, reportID, shownResults(m))
	view := ansi.Strip(m.View())
	assert.NotContains(t, view, "scan again")
	assert.NotContains(t, view, "Scan again")
	m.Update(key("r"))
	assert.Equal(t, screenHome, m.screen, "nothing to scan again")
	assert.Contains(t, m.flash, "nothing to scan again")
}

func TestSessionScanCap(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	m, _ := agentModel(t)
	for range maxSessionScans + 5 {
		m.keep(command{conn: connector(t, "local")}, agent.Scan{Report: coll}, coll.SizeVT())
	}
	require.Len(t, m.scans, maxSessionScans)
	assert.Equal(t, 6, m.scans[0].ID, "the oldest go first")
	assert.Equal(t, maxSessionScans+5, m.scans[len(m.scans)-1].ID)
	assert.Len(t, m.agent.host.Scans(), maxSessionScans)
}

func TestResultsCommand(t *testing.T) {
	m, _ := agentModel(t)
	fakeScans(t, m)
	scanWith(t, m, "local", nil)
	scanWith(t, m, "ssh", map[string]string{"user@host": "admin@box"})
	runLine(m, "/results")
	text := dockText(m)
	assert.Contains(t, text, "#2 ")
	assert.Contains(t, text, "#1 ")
	assert.Less(t, strings.Index(text, "#2 "), strings.Index(text, "#1 "), "newest first")

	runLine(m, "/results 1")
	assert.Equal(t, 1, shownResults(m))
	runLine(m, "/results admin")
	assert.Equal(t, 2, shownResults(m))
	runLine(m, "/results 9")
	assert.Contains(t, dockText(m), `no scan "9" in this session`)
}

// callTool calls one of cnspec's tools as the agent would.
func callTool(t *testing.T, m *model, name, args string) (string, error) {
	t.Helper()
	var tool agent.Tool
	for _, tl := range agent.Tools(m.agent.catalog, m.agent.host) {
		if tl.Name == name {
			tool = tl
		}
	}
	msgs := make(chan tea.Msg, 8)
	m.agent.host.send = func(msg tea.Msg) { msgs <- msg }
	type res struct {
		out string
		err error
	}
	done := make(chan res, 1)
	go func() {
		out, err := tool.Call(t.Context(), []byte(args))
		done <- res{out, err}
	}()
	for {
		select {
		case msg := <-msgs:
			_, cmd := m.Update(msg)
			drive(m, cmd)
		case r := <-done:
			for { // what the tool sent just before it returned
				select {
				case msg := <-msgs:
					_, cmd := m.Update(msg)
					drive(m, cmd)
				default:
					return r.out, r.err
				}
			}
		}
	}
}

// openFinding taps the newest finding card in the chat, as the user would.
func openFinding(t *testing.T, m *model) {
	t.Helper()
	a := m.agent
	n := -1
	for i, e := range a.entries {
		if e.kind == chatFinding {
			n = a.base + i
		}
	}
	require.GreaterOrEqual(t, n, 0, "no finding in the chat")
	m.View()
	h := hitNamed(t, m.dock.hits, fmt.Sprintf("step:%d", n))
	_, cmd := m.Update(click(h.x0, m.dock.y+h.y))
	drive(m, cmd)
	require.NotNil(t, m.details, "the card opens the pane")
	m.View()
}

// findings are the chat's finding cards.
func findings(m *model) []chatEntry {
	var out []chatEntry
	for _, e := range m.agent.entries {
		if e.kind == chatFinding {
			out = append(out, e)
		}
	}
	return out
}

// openOffer opens what the agent offers, as a tap on the offer does.
func openOffer(t *testing.T, m *model) {
	t.Helper()
	require.NotEmpty(t, m.agent.offers, "no offer")
	if cmd := m.takeOffer(0); cmd != nil {
		if msg := cmd(); msg != nil {
			m.Update(msg)
		}
	}
}

func TestResultsToolHistory(t *testing.T) {
	m, _ := agentModel(t)
	fakeScans(t, m)
	scanWith(t, m, "local", nil)
	scanWith(t, m, "ssh", map[string]string{"user@host": "admin@box", "password": secret})

	out, err := callTool(t, m, "findings", `{"action":"history"}`)
	require.NoError(t, err)
	var h struct {
		Scans []struct {
			ID     int
			Target string
			Grade  string
			Failed int
			Assets []string
		}
	}
	require.NoError(t, json.Unmarshal([]byte(out), &h))
	require.Len(t, h.Scans, 2)
	assert.Equal(t, 2, h.Scans[0].ID)
	assert.Contains(t, h.Scans[0].Target, "admin@box")
	assert.Equal(t, "0 F", h.Scans[0].Grade)
	assert.Equal(t, 2, h.Scans[0].Failed)
	assert.NotContains(t, out, secret)

	// list on an older scan, and show opens it
	out, err = callTool(t, m, "findings", `{"action":"list","scan":1,"status":"failed"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"total":2`)
	_, err = callTool(t, m, "findings", `{"action":"summary","scan":7}`)
	assert.ErrorContains(t, err, "no run 7 in this session")

	m.screen = screenHome
	m.closeDetails()
	out, err = callTool(t, m, "show", `{"action":"show","scan":1,"status":"failed","reason":"The older scan had these."}`)
	require.NoError(t, err)
	assert.Contains(t, out, "cnspec shows the user")
	assert.Nil(t, m.details, "a card in the chat, until the user opens it")
	assert.Contains(t, ansi.Strip(m.View()), "The older scan had these.")
	openFinding(t, m)
	assert.Equal(t, 1, shownResults(m))
}

// doneWith is the end of a scan that wrote report, read as the run's
// waiter reads it.
// writeReport writes the Ubuntu fixture as the running scan's report.
func writeReport(t *testing.T, m *model) string {
	t.Helper()
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	report := filepath.Join(m.scan.dir, "report.json")
	f, err := os.Create(report)
	require.NoError(t, err)
	require.NoError(t, reporter.WriteCollection(coll, f))
	require.NoError(t, f.Close())
	return report
}

func doneWith(t *testing.T, report string) scanDoneMsg {
	t.Helper()
	coll, err := reporter.LoadCollectionFile(report)
	require.NoError(t, err)
	return scanDoneMsg{report: report, coll: coll}
}

// The session drops its oldest scans once their reports and output pass
// the size limit, but keeps the newest whatever its size.
func TestSessionSizeCap(t *testing.T) {
	m, _ := agentModel(t)
	c := command{conn: connector(t, "local")}
	for range 3 {
		m.keep(c, agent.Scan{Mode: "sbom"}, maxSessionBytes/2)
	}
	require.Len(t, m.scans, 2, "two halves fit")
	assert.Equal(t, 2, m.scans[0].ID)
	m.keep(c, agent.Scan{Mode: "sbom"}, 2*maxSessionBytes)
	require.Len(t, m.scans, 1, "the newest stays")
	assert.Equal(t, 4, m.scans[0].ID)
}
