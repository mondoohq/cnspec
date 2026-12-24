// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	acp "github.com/coder/acp-go-sdk"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/policy"
)

// The scans finished in this session stay in memory, like artifacts in a
// conversation: home and the connection menu list them, /results
// opens one, the agent reads them with findings, and r rescans one
// with the same form values. Nothing is written to disk: results persist
// in Mondoo Platform, not here, and they end with the process.

// The session keeps at most maxSessionScans scans and about
// maxSessionBytes of their reports and output; the oldest go first, never
// the newest.
const (
	maxSessionScans = 50
	maxSessionBytes = 256 << 20
)

// sessionScan is a finished scan: its results and what is needed to run
// it again, without the secrets.
type sessionScan struct {
	agent.Scan
	conn   forms.Connector
	values map[string]string // the form's values, secret fields left out
	connID int               // the connection to its target
	size   int               // the report's or output's size, in bytes
	lines  []string          // the output's lines, once split
}

// openScanMsg opens a scan of the session.
type openScanMsg struct{ id int }

// keep adds a finished scan or run of command c to the session, and drops
// the oldest over the limits; it returns the new one's id.
func (m *model) keep(c command, s agent.Scan, size int) int {
	s.ID = 1
	if n := len(m.scans); n > 0 {
		s.ID = m.scans[n-1].ID + 1
	}
	s.Time, s.Connector, s.Target = time.Now(), c.conn.Name, targetLabel(c)
	// the target may be disconnected by now, or another one active: both stay
	connID := 0
	if conn := m.connTo(c); conn != nil {
		connID = conn.id
	}
	m.scans = append(m.scans, sessionScan{Scan: s, conn: c.conn, values: c.values, connID: connID, size: size})
	total := 0
	for _, x := range m.scans {
		total += x.size
	}
	drop := max(len(m.scans)-maxSessionScans, 0)
	for total > maxSessionBytes && drop < len(m.scans)-1 {
		total -= m.scans[drop].size
		drop++
	}
	m.scans = slices.Delete(m.scans, 0, drop)
	m.syncSession()
	return s.ID
}

// syncSession hands the open connections and the scans to the start
// screen and the agent's tools.
func (m *model) syncSession() {
	for i := range m.scans {
		m.scans[i].Connection = ""
		for _, c := range m.openConns() {
			if c.id == m.scans[i].connID {
				m.scans[i].Connection = fmt.Sprintf("#%d %s", c.id, c.name())
			}
		}
	}
	scans := make([]agent.Scan, len(m.scans))
	for i, s := range m.scans {
		scans[i] = s.Scan
	}
	m.agent.host.setScans(scans)
}

// nextConn makes the next open connection the one MQL runs on.
func (m *model) nextConn() {
	open := m.openConns()
	if len(open) == 0 {
		return
	}
	i := slices.Index(open, m.shell.active)
	m.shell.active = open[(i+1)%len(open)]
	m.note("MQL runs on " + m.shell.active.name())
}

// targetLabel names what a command scans: the connector and its
// positional arguments, which are never secret fields, though a URI can
// carry a password: its user info is left out.
func targetLabel(c command) string {
	args := make([]string, len(c.args))
	for i, a := range c.args {
		args[i] = noUserinfo(a)
	}
	return strings.TrimSpace(titleOf(c.conn) + " " + strings.Join(args, " "))
}

// userinfo is a URI's scheme and what follows it up to the last @, e.g. in
// mongodb://admin:hunter2@db or https://user:token@repo.
var (
	userinfo  = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://\S*@`)
	uriScheme = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://`)
)

// noUserinfo drops the user info of URIs in s.
func noUserinfo(s string) string { return cutUserinfo(s, func(string) {}) }

// cutUserinfo drops the user info of URIs in s, and hands each to found. A
// password typed as it is can hold an @ or a /, so user info goes up to the
// last @ of the word; only an @ in the path of a URI with neither a user nor
// a port, as in https://host/image@v1, is not one.
func cutUserinfo(s string, found func(info string)) string {
	return userinfo.ReplaceAllStringFunc(s, func(match string) string {
		var out strings.Builder
		rest := strings.TrimSuffix(match, "@")
		for {
			at := uriScheme.FindStringIndex(rest)
			if at == nil {
				return out.String() + rest + "@"
			}
			out.WriteString(rest[:at[1]])
			rest = rest[at[1]:]
			i := strings.IndexAny(rest, "/?#")
			if i < 0 || strings.ContainsAny(rest[:i], ":@") {
				found(rest)
				return out.String()
			}
			out.WriteString(rest[:i])
			rest = rest[i:] // another URI can follow in the same word
		}
	})
}

// uriSecrets are the credentials in the URIs of s: their passwords, as
// written and decoded, and a user name long enough to be a token.
func uriSecrets(s string) []string {
	var out []string
	cutUserinfo(s, func(info string) {
		user, password, _ := strings.Cut(info, ":")
		if len(user) < 20 {
			user = ""
		}
		for _, v := range []string{user, password} {
			if v == "" {
				continue
			}
			out = append(out, v)
			if d, err := url.PathUnescape(v); err == nil && d != v {
				out = append(out, d)
			}
		}
	})
	return out
}

func (m *model) scanByID(id int) *sessionScan {
	if id == reportID {
		return m.report
	}
	i := slices.IndexFunc(m.scans, func(s sessionScan) bool { return s.ID == id })
	if i < 0 {
		return nil
	}
	return &m.scans[i]
}

// openScan opens a scan of the session: its step's details on home, or a
// run's output.
func (m *model) openScan(id int) error {
	s := m.scanByID(id)
	if s == nil {
		return fmt.Errorf("no scan %d in this session", id)
	}
	if s.Report == nil {
		m.openOutput(id)
		return nil
	}
	n := m.scanStepOf(s)
	m.goHome()
	if p := m.details; p == nil || p.entry != n || p.scan == nil {
		m.openDetails(n)
		m.details.scan = newScanPane(s)
	}
	m.focusPane(true)
	m.shownScan = id
	m.agent.host.setReport(s.Report)
	return nil
}

// scanStepOf is the chat's step of scan s, by absolute index; when the
// chat has none (a report file, or a cleared chat), it gets one.
func (m *model) scanStepOf(s *sessionScan) int {
	a := m.agent
	for i := len(a.entries) - 1; i >= 0; i-- {
		if e := a.entries[i]; e.kind == chatScan && e.ref == s.ID {
			return a.base + i
		}
	}
	info := summarizeScan(s.Report, 0)
	title := "Scan " + s.Target
	if s.conn.Name == "" {
		title = "Results of " + s.Target
	}
	a.entries = append(a.entries, chatEntry{kind: chatScan, text: title, ref: s.ID,
		status: acp.ToolCallStatusCompleted, summary: scanSummary(s.Target, s.Scan), scan: &info})
	return a.base + len(a.entries) - 1
}

// reportID is the id of a --report file's results.
const reportID = -1

// keepReport keeps the results of a report file, apart from the session's
// scans; their id is reportID.
func (m *model) keepReport(coll *policy.ReportCollection, name string) int {
	m.report = &sessionScan{Scan: agent.Scan{ID: reportID, Time: time.Now(), Target: name, Report: coll}, size: coll.SizeVT()}
	return reportID
}

// finished tells the user a scan or run that ended off screen is there:
// a dock line to tap, or ctrl+o.
func (m *model) finished(id int) {
	s := m.scanByID(id)
	if s == nil {
		return
	}
	what := "Scan"
	if s.Report == nil {
		what = modes[s.Mode].title
	}
	m.agent.offer(offer{kind: "finished", label: what + " of " + s.Target + " finished · Results",
		open: func(m *model) tea.Cmd {
			if err := m.openScan(id); err != nil {
				m.note(err.Error())
			}
			return nil
		}})
}

// findScan is the scan a /results argument names: its number, or words of
// its target.
func (m *model) findScan(arg string) *sessionScan {
	if n, err := strconv.Atoi(strings.TrimPrefix(arg, "#")); err == nil {
		return m.scanByID(n)
	}
	for i := len(m.scans) - 1; i >= 0; i-- {
		if strings.Contains(strings.ToLower(m.scans[i].Target), strings.ToLower(arg)) {
			return &m.scans[i]
		}
	}
	return nil
}

// scanLine is a scan in a list: time, target, grade and failed checks.
func scanLine(s agent.Scan, now time.Time) string {
	if s.Report == nil && s.Mode != "" {
		n := strings.Count(strings.TrimRight(s.Output, "\n"), "\n") + 1
		return fmt.Sprintf("%s · %d lines · %s", modes[s.Mode].short, n, ago(now.Sub(s.Time)))
	}
	grade, failed, _ := agent.Grade(s.Report)
	parts := []string{ago(now.Sub(s.Time))}
	if score, letter, ok := strings.Cut(grade, " "); ok {
		parts = append(parts, "grade "+letter+" ("+score+")")
	}
	return strings.Join(append(parts, fmt.Sprintf("%d failed", failed)), " · ")
}

// ago is a duration as people say it.
func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// resultsCommand is /results: the last results, the session's list, or
// one scan of it.
func (m *model) resultsCommand(arg string) tea.Cmd {
	a := m.agent
	switch {
	case arg == "" && len(m.scans) > 1:
		var b strings.Builder
		b.WriteString("scans of this session (/results <number> opens one):")
		now := time.Now()
		for _, s := range slices.Backward(m.scans) {
			fmt.Fprintf(&b, "\n  #%d %s · %s", s.ID, s.Target, scanLine(s.Scan, now))
		}
		m.note(b.String())
		a.expanded = true
		return nil
	case arg != "":
		s := m.findScan(arg)
		if s == nil {
			m.note(fmt.Sprintf("no scan %q in this session; /results lists them", arg))
			return nil
		}
		a.expanded = false
		return func() tea.Msg { return openScanMsg{s.ID} }
	case len(m.scans) == 0 && m.report == nil:
		m.note("no results yet; /scan starts a scan")
		return nil
	}
	a.expanded = false
	id := reportID
	if len(m.scans) > 0 {
		id = m.scans[len(m.scans)-1].ID
	}
	return func() tea.Msg { return openScanMsg{id} }
}
