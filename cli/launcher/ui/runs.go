// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"go.mondoo.com/cnspec/cli/launcher/agent"
)

// Besides scans, a form can run cnspec's other commands on its target:
// vuln, sbom, aibom and discover. Their output is what they print, kept in
// memory with the session's scans: the output screen shows it, the agent
// reads it with findings' output action, and r runs it again. Nothing is
// written to disk.

// modeInfo describes a mode: its button, its title and what it does.
type modeInfo struct{ button, title, short string }

var modes = map[string]modeInfo{
	"scan":     {"▶ Scan", "Scan", "scan"},
	"vuln":     {"▶ Vulnerabilities", "Vulnerabilities", "vulns"},
	"sbom":     {"▶ SBOM", "SBOM", "SBOM"},
	"aibom":    {"▶ AIBOM", "AIBOM", "AIBOM"},
	"discover": {"▶ Discover", "Discover", "assets"},
}

// modeOf is a command's mode, scan when it has none.
func modeOf(c command) string {
	if c.mode == "" {
		return "scan"
	}
	return c.mode
}

// maxOutput is how much of a run's output is kept.
const maxOutput = 1 << 20

// supports tells whether a connector can run a mode; scan and connect
// run everywhere.
func (m *model) supports(mode, connector string) bool {
	if mode == "" || mode == "scan" || mode == "connect" {
		return true
	}
	return slices.Contains(m.opts.Modes[mode], connector)
}

// modeConnectors says which connectors run a mode, for an error.
func (m *model) modeConnectors(mode string) string {
	names := m.opts.Modes[mode]
	if len(names) > 12 {
		return strings.Join(names[:12], ", ") + fmt.Sprintf(" and %d more", len(names)-12)
	}
	return strings.Join(names, ", ")
}

// addRun keeps a finished run of another mode than scan.
func (m *model) addRun(c command, output string) int {
	return m.keep(c, agent.Scan{Mode: modeOf(c), Output: output}, len(output))
}

// outputState is the output screen: a run of the session and the first
// line shown.
type outputState struct {
	id, top int
	from    screen
}

// openOutput shows a run's output.
func (m *model) openOutput(id int) {
	from := m.screen
	if from == screenOutput || from == screenScan || from == screenForm || from == screenConn {
		from = screenHome
	}
	m.output = outputState{id: id, from: from}
	m.screen, m.dockFocus = screenOutput, false
}

func (m *model) outputLines() (*sessionScan, []string) {
	s := m.scanByID(m.output.id)
	if s == nil {
		return nil, nil
	}
	if s.lines == nil { // the output does not change: split it once
		out := strings.TrimRight(s.Output, "\n")
		if out == "" {
			out = "(no output)"
		}
		s.lines = strings.Split(out, "\n")
	}
	return s, s.lines
}

func (m *model) outputScreen() string {
	w, h := m.frameSize()
	m.sizeFlags()
	return m.withDock(w, h, func(ch int) []string { return m.outputView(w, ch, footerShown(h)) })
}

func (m *model) outputView(w, h int, footer bool) []string {
	sw, sh := m.frameSize()
	compact := small(sw, sh)
	s, lines := m.outputLines()
	if s == nil {
		return fit([]string{"this run is gone"}, w, h)
	}
	title := modes[s.Mode].title
	target := s.Target
	if c := m.connByID(s.connID); c != nil {
		target = c.name()
	}
	hdr := m.header(w, compact, title+" · "+target, []string{homeCrumb, target, title},
		styleDim.Render(fmt.Sprintf("run %d · %s · %d lines", s.ID, s.Time.Format("15:04"), len(lines))))
	foot := 0
	if footer {
		foot = 1
	}
	bodyH := max(h-len(hdr)-foot, 3)
	inner := w - 4
	room := max(bodyH-2, 1)
	if compact { // a phone wraps the lines: cut, they would say little
		var wrapped []string
		for _, l := range lines {
			wrapped = append(wrapped, strings.Split(ansi.Hardwrap(l, inner, true), "\n")...)
		}
		lines = wrapped
	}
	m.output.top = min(max(m.output.top, 0), max(len(lines)-room, 0))
	shown := slices.Clone(lines[m.output.top:min(len(lines), m.output.top+room)])
	for i, l := range shown {
		shown[i] = ansi.Truncate(l, inner, "…")
	}
	more := ""
	if len(lines) > room {
		more = fmt.Sprintf("%d–%d of %d", m.output.top+1, m.output.top+len(shown), len(lines))
	}
	out := append(hdr, strings.Split(box(shown, w, bodyH, title, "", more, !m.dockFocus), "\n")...)
	out = fit(out, w, h-foot)
	if footer {
		keys := []keyHelp{{"↑↓", "scroll", 10}, {"s", "run again", 9}}
		keys = append(keys, m.escHelp()...)
		keys = append(keys, keyHelp{"tab", "next", 5}, keyHelp{"ctrl+c", "quit", 4})
		out = append(out, helpLine(keys, w, compact))
	}
	return out
}

// outputKey handles a key on the output screen.
func (m *model) outputKey(k tea.KeyMsg) tea.Cmd {
	_, h := m.frameSize()
	page := max(h-8, 1)
	switch k.String() {
	case "up", "k":
		m.output.top--
	case "down", "j":
		m.output.top++
	case "pgup":
		m.output.top -= page
	case "pgdown", " ":
		m.output.top += page
	case "home", "g":
		m.output.top = 0
	case "end", "G":
		m.output.top = 1 << 30
	}
	return nil
}

// outputMouse scrolls with the wheel.
func (m *model) outputMouse(msg tea.MouseMsg) {
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		m.output.top -= 3
	case tea.MouseButtonWheelDown:
		m.output.top += 3
	}
}

// connByID is the open connection with id, or nil.
func (m *model) connByID(id int) *connection {
	for _, c := range m.shell.conns {
		if c.id == id {
			return c
		}
	}
	return nil
}
