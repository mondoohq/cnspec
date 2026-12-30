// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// Home is the chat, on one target: the header has the cnspec badge and, on
// the right, a chip with the target and the state of its connection. The
// chat fills the rest, with the prompt boxed at the bottom. Ask, MQL,
// ▶ Scan and the slash commands without a target act on the chip's target;
// a tap on the chip, ctrl+k or /connect opens the connection menu
// (connmenu.go), which switches it. Results, a scan, a run's output, the
// agents, the sign-in and the forms open on top of home, and esc comes back
// to it. Home is the bottom of the navigation stack.

// chipText is the chip's text: the state's dot, the target and ▾.
func (m *model) chipText(room int) (dot, name string) {
	c := m.shell.active
	if c == nil {
		return styleDim.Render("○"), "No target"
	}
	dot = styleDim.Render("○") // connects on its first query
	switch {
	case c.err != "":
		dot = styleError.Render("✗")
	case c.connecting:
		dot = styleWarn.Render("◌")
	case c.session != nil:
		dot = styleOK.Render("●")
	}
	return dot, ansi.Truncate(c.name(), max(room, 1), "…")
}

// homeHeader is home's header: the badge on the left, the chip on the
// right; one line on a small screen, else a blank line under it. It
// returns the lines and the chip's tap target.
func (m *model) homeHeader(w int, compact bool) ([]string, hit) {
	line, chip := m.withChip(styleBadge.Render("cnspec"), w, compact)
	lines := []string{line}
	if !compact {
		lines = append(lines, "")
	}
	return lines, chip
}

// withChip is a screen's header line, left (the badge and crumbs) with the
// chip on the right: every screen has the same one. On a narrow screen the
// crumbs give way first, then the target's name.
func (m *model) withChip(left string, w int, compact bool) (string, hit) {
	left = strings.TrimRight(left, " ")
	room := 40
	if compact {
		room = w / 2
	}
	room = max(min(room, w-ansi.StringWidth(left)-8), 6)
	dot, name := m.chipText(room)
	chip := dot + " " + styleStrong.Render(name) + styleAccent.Render(" ▾")
	if m.screen == screenHome && m.homeFocus == homeChip {
		chip = dot + " " + stylePrimary.Render(name+" ▾") // tab reached it: enter opens the menu
	}
	if m.screen == screenConn {
		chip = dot + " " + styleTitle.Render(name) + styleAccent.Render(" ▴")
	}
	if compact && m.screen != screenHome && ansi.StringWidth(left)+ansi.StringWidth(chip)+3 > w {
		chip = dot + styleAccent.Render(" ▾") // a phone's screen keeps its title; the menu names the target
	}
	cw := ansi.StringWidth(chip) + 2
	x := max(w-cw, 0)
	left = ansi.Truncate(strings.TrimRight(left, " "), max(x-1, 0), "…")
	line := left + strings.Repeat(" ", max(x-ansi.StringWidth(left), 0)) + " " + chip + " "
	return ansi.Truncate(line, w, ""), hit{0, x, w, "conn-menu"}
}

// chipOver puts the chip on a screen's header line, the first: a line that
// starts with the cnspec badge.
func (m *model) chipOver(view string) string {
	lines := strings.SplitN(view, "\n", 2)
	if !strings.HasPrefix(ansi.Strip(lines[0]), " cnspec ") {
		return view
	}
	w, h := m.frameSize()
	lines[0], m.chip = m.withChip(lines[0], w, small(w, h))
	return strings.Join(lines, "\n")
}

// homeView is home: the header with the chip, the chat filling the body,
// and the chat's key help.
func (m *model) homeView() string {
	w, h := m.frameSize()
	m.sizeFlags()
	compact := small(w, h)
	head, chip := m.homeHeader(w, compact)
	m.chip = chip
	m.crumbs = nil
	foot := 0
	if footerShown(h) {
		foot = 1
	}
	bodyH := max(h-len(head)-foot, 4)
	chatW, paneW := w, 0
	if m.paneSplit() { // the details beside the chat
		chatW, paneW = m.splitWidths(w)
	}
	dock, d := m.dockView(chatW, bodyH)
	d.y = len(head)
	m.dock = d
	body := fit(dock, chatW, bodyH)
	if chatW < w {
		p := m.details
		p.x0, p.y0 = chatW, len(head)
		pane := m.detailsView(paneW, bodyH, false)
		for i := range body {
			body[i] += pane[i]
		}
	}
	out := append(head, body...)
	if foot == 1 {
		out = append(out, m.dockHelp(w))
	}
	return strings.Join(fit(out, w, h), "\n")
}

// homeName is the chip's target in a sentence: "this computer", or its
// name.
func (m *model) homeName() string {
	c := m.shell.active
	switch {
	case c == nil:
		return ""
	case c.name() == localLabel:
		return "this computer"
	}
	return c.name()
}

// homeEmpty is what home shows before anything was said: the question,
// the quick actions as buttons, and the session's scans. Hits are relative
// to its first line.
func (m *model) homeEmpty(w, room int) ([]string, []hit) {
	var lines []string
	var hits []hit
	center := func(s string, act string) {
		s = ansi.Truncate(s, w-2, "…")
		x := max((w-ansi.StringWidth(s))/2, 0)
		if act != "" {
			hits = append(hits, hit{len(lines), x, x + ansi.StringWidth(s), act})
		}
		lines = append(lines, strings.Repeat(" ", x)+s)
	}
	c := m.shell.active
	name := "your systems"
	if c != nil {
		name = c.name()
	}
	last := m.lastResults(c)
	switch {
	case m.agent.none():
		center(styleStrong.Render("Query "+name+" with MQL, or scan it"), "")
		hint := "Type MQL below, e.g. packages { name }, or / for commands."
		if w < 62 {
			hint = "Type MQL below, or / for commands."
		}
		center(styleDim.Render(hint), "")
		lines = append(lines, "")
	default:
		center(styleStrong.Render("What do you want to know about "+name+"?"), "")
		hint := "Ask in your own words, type MQL, or / for commands."
		if w < 56 {
			hint = "Ask, type MQL, or / for commands."
		}
		center(styleDim.Render(hint), "")
		lines = append(lines, "")
	}

	// the quick actions, in a row when they fit, else one under another
	type button struct{ label, act string }
	scan := "▶ Scan " + m.homeName()
	switch {
	case c == nil:
		scan = "▶ Scan…"
	case last != nil:
		scan = "▶ Scan again"
	}
	bs := []button{{scan, "home-scan"}, {"⌕ Query with MQL", "home-mql"}, {"+ Connect a target…", "connect"}}
	m.quickActs = nil
	for _, b := range bs {
		m.quickActs = append(m.quickActs, b.act)
	}
	render := func(i int, b button) string {
		st := styleButton
		if m.homeFocus == homeActions && i == m.quick || m.homeFocus != homeActions && i == 0 {
			st = stylePrimary // the highlighted one, or the first: what enter would do there
		}
		return st.Render(ansi.Truncate(b.label, max(w-6, 4), "…"))
	}
	total := 0
	for i, b := range bs {
		total += ansi.StringWidth(render(i, b)) + 2
	}
	if total-2 <= w-2 {
		x := (w - (total - 2)) / 2
		row := strings.Repeat(" ", x)
		for i, b := range bs {
			r := render(i, b)
			hits = append(hits, hit{len(lines), x, x + ansi.StringWidth(r), b.act})
			row += r + "  "
			x += ansi.StringWidth(r) + 2
		}
		lines = append(lines, row)
	} else {
		for i, b := range bs {
			center(render(i, b), b.act)
		}
	}

	if m.agent.none() && len(lines)+2 <= room {
		lines = append(lines, "")
		center(styleAccent.Render("Connect an agent to talk to cnspec ›"), "agents")
	}
	// the session's scans, newest first, while there is room
	if len(m.scans) > 0 && len(lines)+3 <= room {
		lines = append(lines, "")
		center(styleSection.Render(fmt.Sprintf("SCANS IN THIS SESSION (%d)", len(m.scans))), "")
		now := time.Now()
		lw := min(w-4, 72)
		x := max((w-lw)/2, 1)
		for i := len(m.scans) - 1; i >= 0 && len(lines) < room; i-- {
			s := m.scans[i]
			text := ansi.Truncate(styleDim.Render(fmt.Sprintf("#%d  ", s.ID))+s.Target+styleDim.Render(" · "+scanLine(s.Scan, now)), lw-2, "…") + styleAccent.Render(" ›")
			hits = append(hits, hit{len(lines), x, x + lw, fmt.Sprintf("open-scan:%d", s.ID)})
			lines = append(lines, strings.Repeat(" ", x)+text)
		}
	}
	return lines, hits
}

// homeAct does one of home's quick actions.
func (m *model) homeAct(act string, n int) tea.Cmd {
	switch act {
	case "home-scan":
		if c := m.shell.active; c != nil {
			return m.scanConn(c)
		}
		return m.openPicker()
	case "home-mql":
		return m.mqlOn(nil)
	case "connect":
		return m.openPickerToConnect()
	case "conn-menu":
		return m.openConnMenu()
	case "open-scan":
		return func() tea.Msg { return openScanMsg{n} }
	}
	return nil
}

// lastResults is the latest scan of the session with results on c.
func (m *model) lastResults(c *connection) *sessionScan {
	if c == nil {
		return nil
	}
	for _, s := range m.connScans(c) {
		if s.Report != nil {
			return m.scanByID(s.ID)
		}
	}
	return nil
}

// goHome shows home, its chat with the focus.
func (m *model) goHome() {
	m.screen, m.dockFocus = screenHome, true
}

// openPicker opens the catalog to connect a target, on top of the screen
// shown: esc goes back to it.
func (m *model) openPicker() tea.Cmd {
	from := m.screen
	if from == screenPicker || from == screenForm {
		from = screenHome
	}
	m.pickerFrom = from
	m.start.home()
	m.start.connect = false
	m.start.focus = focusCatalog
	m.screen, m.dockFocus = screenPicker, false
	return nil
}

// openPickerToConnect opens the catalog from + Connect a target…: the form
// of what is picked there connects.
func (m *model) openPickerToConnect() tea.Cmd {
	cmd := m.openPicker()
	m.start.connect = true
	return cmd
}

// homeFocus is where the keys go on home.
type homeFocus int

const (
	homeInput   homeFocus = iota
	homeActions           // the quick actions under the greeting
	homeChip              // the connection chip
)

// modeKey is the key help's key for Ask ⇄ MQL: shift+tab on home, where
// tab moves between the input, the quick actions and the chip.
func modeKey(s screen) string {
	if s == screenHome {
		return "shift+tab"
	}
	return "ctrl+t"
}

// homeNavKey moves home's focus: with the input empty, ←→ go to the quick
// actions and choose one, enter runs it; tab goes input → actions → chip →
// input; esc and typing go back to the input; shift+tab switches Ask and
// MQL. It reports whether it used the key.
func (m *model) homeNavKey(k tea.KeyMsg) (tea.Cmd, bool) {
	if m.screen != screenHome || !m.dockFocus || m.menuOpen() || m.suggestOpen() || m.agent.asking() != nil {
		m.homeFocus = homeInput
		return nil, false
	}
	a := m.agent
	acts := m.quickActs
	if m.homeFocus == homeActions && len(acts) == 0 || a.input != "" {
		m.homeFocus = homeInput // text in the input: the keys edit it
	}
	s := k.String()
	if s == "shift+tab" {
		m.toggleMQL()
		return nil, true
	}
	switch m.homeFocus {
	case homeInput:
		switch {
		case s == "tab" && len(acts) > 0:
			m.homeFocus, m.quick = homeActions, 0
		case s == "tab":
			m.homeFocus = homeChip
		case (s == "right" || s == "left") && a.input == "" && len(acts) > 0:
			m.homeFocus, m.quick = homeActions, 0
			if s == "left" {
				m.quick = len(acts) - 1
			}
		default:
			return nil, false
		}
		return nil, true
	case homeActions:
		switch s {
		case "left":
			m.quick = max(m.quick-1, 0)
		case "right":
			m.quick = min(m.quick+1, len(acts)-1)
		case "tab":
			m.homeFocus = homeChip
		case "esc", "up", "down":
			m.homeFocus = homeInput
		case "enter":
			act := acts[min(m.quick, len(acts)-1)]
			m.homeFocus = homeInput
			return m.homeAct(act, 0), true
		default:
			m.homeFocus = homeInput // typing edits the input again
			return nil, false
		}
		return nil, true
	case homeChip:
		switch s {
		case "enter":
			m.homeFocus = homeInput
			return m.openConnMenu(), true
		case "left":
			if len(acts) > 0 {
				m.homeFocus, m.quick = homeActions, len(acts)-1
			}
		case "tab", "esc", "down":
			m.homeFocus = homeInput
		default:
			m.homeFocus = homeInput
			return nil, false
		}
		return nil, true
	}
	return nil, false
}
