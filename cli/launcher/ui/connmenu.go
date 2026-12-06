// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// The connection menu drops down from home's chip (a tap, ctrl+k or
// /connect). It shows the chip's target in full (its state, ▶ Scan, MQL,
// its results and Disconnect, the asset details, the assets it discovered
// and the session's scans of it), then the other open connections, one tap
// to switch, and "+ Connect a target…", which opens the catalog. On a small
// screen it takes the whole screen, with ‹ Back. Only the user switches the
// target: no agent tool opens this menu or changes the chip.

// connMenu is the menu's state and its layout as drawn.
type connMenu struct {
	from screen // the screen under it
	sel  int    // the selected item, in acts
	top  int    // where the wheel scrolled it to
	acts []string
	// scope is the space signed in to, read when the menu opened
	scope string
	// x, y, w is the box on screen; hits are relative to the screen
	x, y, w int
	hits    []hit
}

// openConnMenu opens the menu over the screen shown.
func (m *model) openConnMenu() tea.Cmd {
	if m.screen == screenConn {
		return nil
	}
	from := m.screen
	if from == screenForm || from == screenPicker || from == screenLogin || from == screenAgents {
		from = screenHome
	}
	m.cmenu = connMenu{from: from, scope: scope()} // read once: it reads the config
	if c := m.shell.active; c != nil && c.session != nil {
		m.cmenu.sel = 0
	}
	m.screen = screenConn
	if c := m.shell.active; c != nil {
		return m.connectConn(c) // its details come with the connection
	}
	return nil
}

// closeConnMenu goes back to the screen under the menu.
func (m *model) closeConnMenu() {
	m.screen = m.cmenu.from
	m.dockFocus = m.screen == screenHome
}

// connActions are the buttons for the chip's target.
func (m *model) connActions(c *connection) []struct{ label, act string } {
	acts := []struct{ label, act string }{{"▶ Scan", "scan"}, {"MQL", "mql"}}
	if m.scanOn(c) {
		acts[0] = struct{ label, act string }{"Scan running ›", "scan-running"}
	}
	if m.connResults(c) != nil {
		acts = append(acts, struct{ label, act string }{"Results ›", "results"})
	}
	return append(acts, struct{ label, act string }{"Disconnect", "disconnect"})
}

// connState is a connection's state, for the user, and its style.
func connState(c *connection) (string, func(...string) string) {
	switch {
	case c.connecting:
		return "◌ connecting…", styleDim.Render
	case c.err != "":
		return "✗ " + c.err + " · retries on the next query", styleWarn.Render
	case c.session == nil:
		return "○ not connected", styleDim.Render
	}
	return "● connected", styleOK.Render
}

// connMenuBody fills p with the menu, inner wide; every tap target is an
// item ↑↓ move through, in the order added.
func (m *model) connMenuBody(p *panel) []string {
	var acts []string
	item := func(x0, x1 int, act string) bool {
		p.tap(x0, x1, act)
		acts = append(acts, act)
		return len(acts)-1 == m.cmenu.sel
	}
	w := p.inner
	c := m.shell.active
	m.menuStatus(p)
	if c != nil {
		p.add("")
		head := styleStrong.Render(c.name())
		if l := targetLabel(c.cmd); l != c.name() {
			head += styleDim.Render("  " + l)
		}
		p.line(head)
		// the buttons, each an item
		var row []string
		x := 0
		for i, b := range m.connActions(c) {
			s, sf := styleButton, styleButtonFocus
			if i == 0 {
				s, sf = stylePrimary, stylePrimaryFocus
			}
			r := s.Render(b.label)
			if item(x, x+ansi.StringWidth(r), b.act) {
				r = sf.Render(b.label)
			}
			row = append(row, r)
			x += ansi.StringWidth(r) + 2
		}
		p.add(strings.Join(row, "  "))
		if c.session != nil {
			if assets := c.session.Assets(); len(assets) > 1 {
				p.add("")
				p.line(styleSection.Render(fmt.Sprintf("ASSETS (%d)", len(assets))) + styleDim.Render(" · MQL runs on the one marked ›"))
				for i, a := range assets {
					mark := "  "
					if i == c.session.Current() {
						mark = styleAccent.Render("› ")
					}
					text := a.Name
					if a.Platform != "" {
						text += styleDim.Render("  " + a.Platform)
					}
					if item(0, w, fmt.Sprintf("asset:%d", i)) {
						text = styleSelect.Render(ansi.Strip(text))
					}
					p.line(mark + text)
				}
			}
		}
		if len(c.details) > 0 {
			p.add("")
			p.line(styleSection.Render("DETAILS"))
			lw := 0
			for _, d := range c.details {
				lw = max(lw, len(d.label))
			}
			for _, d := range c.details {
				p.line(styleDim.Render(fmt.Sprintf("%-*s  ", lw, d.label)) + d.value)
			}
		} else if c.session != nil {
			if a := c.session.Assets(); len(a) == 1 && a[0].Platform != "" {
				p.line(styleDim.Render(a[0].Platform))
			}
		}
		if scans := m.connScans(c); len(scans) > 0 {
			p.add("")
			p.line(styleSection.Render(fmt.Sprintf("SCANS IN THIS SESSION (%d)", len(scans))))
			now := time.Now()
			for _, s := range scans {
				text := styleDim.Render(fmt.Sprintf("#%d  ", s.ID)) + scanLine(s.Scan, now) + styleAccent.Render("  ›")
				if item(0, w, fmt.Sprintf("open-scan:%d", s.ID)) {
					text = styleSelect.Render(ansi.Strip(text))
				}
				p.line(text)
			}
		}
	} else {
		p.line(styleDim.Render("No target: connect one to scan it or query it with MQL."))
	}
	var others []*connection
	for _, o := range m.openConns() {
		if o != c {
			others = append(others, o)
		}
	}
	if len(others) > 0 {
		p.add("")
		p.line(styleSection.Render("OTHER CONNECTIONS"))
		for _, o := range others {
			state, st := connState(o)
			dot := st(strings.Fields(state)[0])
			text := o.name() + styleDim.Render("  "+targetLabel(o.cmd)) + styleAccent.Render("  ›")
			if item(0, w, fmt.Sprintf("switch:%d", o.id)) {
				text = styleSelect.Render(ansi.Strip(text))
			}
			p.line(dot + " " + text)
		}
	}
	p.add("")
	text := styleAccent.Render("+ Connect a target…")
	if item(0, w, "connect") {
		text = styleSelect.Render("+ Connect a target…")
	}
	p.line(text)
	return acts
}

// menuStatus is the menu's top: the connection's state, cnspec's version,
// the sign-in and the agent; where the screens' headers once said them.
func (m *model) menuStatus(p *panel) {
	// taps only: ↑↓ keep to the target's items; /login and the agents
	// have their keys
	item := func(x0, x1 int, act string) bool { p.tap(x0, x1, act); return false }
	label := func(s string) string { return styleDim.Render(fmt.Sprintf("%-9s", s)) }
	c := m.shell.active
	switch {
	case c == nil:
		p.line(label("status") + styleDim.Render("○ no target"))
	case c.connecting:
		p.line(label("status") + styleWarn.Render("◌ Connecting…"))
	case c.err != "":
		t := label("status") + styleError.Render("✗ "+c.err) + styleDim.Render(" · ")
		x := ansi.StringWidth(t)
		retry := styleAccent.Render("Retry")
		if item(x, x+len("Retry"), "retry") {
			retry = styleSelect.Render("Retry")
		}
		p.wrap(t+retry, func(s ...string) string { return strings.Join(s, " ") }, "         ")
	case c.session == nil:
		p.line(label("status") + styleDim.Render("○ not connected: connects on its first query"))
	default:
		parts := []string{"Connected to " + c.name()}
		get := func(l string) string {
			for _, d := range c.details {
				if d.label == l {
					return d.value
				}
			}
			return ""
		}
		if v := strings.TrimSpace(get("Platform") + " " + get("Version")); v != "" {
			parts = append(parts, v)
		}
		if a := get("Architecture"); a != "" {
			parts = append(parts, a)
		}
		p.line(label("status") + styleOK.Render("● ") + strings.Join(parts, styleDim.Render(" · ")))
	}
	p.line(label("cnspec") + version())
	if s := m.cmenu.scope; s != "" {
		p.line(label("sign-in") + "Signed in" + styleDim.Render(" · "+scopeName(s)))
	} else {
		t := label("sign-in") + styleDim.Render("Not signed in · ")
		x := ansi.StringWidth(t)
		l := styleAccent.Render("/login")
		if item(x, x+len("/login"), "login") {
			l = styleSelect.Render("/login")
		}
		p.line(t + l)
	}
	a := m.agent
	if a.none() {
		t := label("agent") + styleDim.Render("No agent · ")
		x := ansi.StringWidth(t)
		l := styleAccent.Render("Connect ›")
		if item(x, x+len("Connect ›"), "agents") {
			l = styleSelect.Render("Connect ›")
		}
		p.line(t + l)
	} else {
		t := label("agent") + "via " + agentLabel(a.current())
		x := ansi.StringWidth(label("agent"))
		if item(x, ansi.StringWidth(t), "agents") {
			t = label("agent") + styleSelect.Render("via "+agentLabel(a.current()))
		}
		p.line(t)
	}
}

// scopeName is the part of a space's MRN a person reads: "spaces/xyz".
func scopeName(mrn string) string {
	parts := strings.Split(strings.TrimRight(mrn, "/"), "/")
	if n := len(parts); n >= 2 {
		return parts[n-2] + "/" + parts[n-1]
	}
	return mrn
}

// connMenuView is the menu over the screen under it: a box below the
// chip, or the whole screen when it is small.
func (m *model) connMenuView() string {
	w, h := m.frameSize()
	compact := small(w, h)
	keys := []keyHelp{{"↑↓", "select", 9}, {"enter", "open", 10}, {"s", "scan", 8}, {"m", "MQL", 7}}
	keys = append(keys, m.escHelp()...)
	keys = append(keys, keyHelp{"ctrl+c", "quit", 4}, selectHelp)
	if compact {
		p := newPanel(w)
		m.cmenu.acts = m.connMenuBody(p)
		m.clampMenuSel()
		p.top = &m.cmenu.top
		head := []string{compactHeader(w, "Connections", true)}
		lines, hits := p.draw(head, w, h, "Target", true, footerShown(h), true, keys, 0)
		m.cmenu.x, m.cmenu.y, m.cmenu.w, m.cmenu.hits = 0, 0, w, hits
		return strings.Join(fit(lines, w, h), "\n")
	}
	bw := min(64, w-4)
	p := newPanel(bw)
	m.cmenu.acts = m.connMenuBody(p)
	m.clampMenuSel()
	p.top = &m.cmenu.top
	foot := 0
	if footerShown(h) {
		foot = 1
	}
	bh := min(len(p.body)+2, h-2-foot)
	lines, hits := p.draw(nil, bw, bh, "Connection", true, false, false, nil, 0)
	x, y := w-bw, 1 // under the chip, over the chat's right border
	m.cmenu.x, m.cmenu.y, m.cmenu.w = x, y, bw
	m.cmenu.hits = nil
	for _, ht := range hits {
		m.cmenu.hits = append(m.cmenu.hits, hit{ht.y + y, ht.x0 + x, ht.x1 + x, ht.act})
	}
	bg := m.screenBelow(m.cmenu.from)
	out := overlay(bg, formView{x: x, y: y, w: bw, h: len(lines), lines: lines}, w, h)
	if foot == 1 {
		out[len(out)-1] = helpLine(keys, w, false)
	}
	return strings.Join(fit(out, w, h), "\n")
}

// screenBelow draws a screen without making it the one shown.
func (m *model) screenBelow(s screen) string {
	cur := m.screen
	m.screen = s
	defer func() { m.screen = cur }()
	return m.view()
}

func (m *model) clampMenuSel() {
	m.cmenu.sel = min(max(m.cmenu.sel, 0), max(len(m.cmenu.acts)-1, 0))
}

// connMenuKey handles a key in the menu.
func (m *model) connMenuKey(k tea.KeyMsg) tea.Cmd {
	n := len(m.cmenu.acts)
	switch k.String() {
	case "up", "left", "k", "shift+tab":
		m.cmenu.sel = max(m.cmenu.sel-1, 0)
	case "down", "right", "j", "tab":
		m.cmenu.sel = min(m.cmenu.sel+1, max(n-1, 0))
	case "home", "g":
		m.cmenu.sel = 0
	case "end", "G":
		m.cmenu.sel = max(n-1, 0)
	case "enter", " ":
		if m.cmenu.sel < n {
			act, i := hit{act: m.cmenu.acts[m.cmenu.sel]}.arg()
			return m.connAct(act, i)
		}
	case "s":
		return m.connAct("scan", 0)
	case "m":
		return m.connAct("mql", 0)
	case "ctrl+k":
		m.closeConnMenu()
	}
	return nil
}

// connMenuMouse handles a tap or the wheel in the menu; a tap outside it
// closes it.
func (m *model) connMenuMouse(msg tea.MouseMsg) tea.Cmd {
	if step := wheel(msg); step != 0 {
		m.cmenu.top += step
		return nil
	}
	if !isClick(msg) {
		return nil
	}
	if h, ok := hitAt(m.cmenu.hits, msg.X, msg.Y); ok {
		act, n := h.arg()
		if i := slices.Index(m.cmenu.acts, h.act); i >= 0 {
			m.cmenu.sel = i
		}
		return m.connAct(act, n)
	}
	w, _ := m.frameSize()
	if msg.X < m.cmenu.x || msg.X >= m.cmenu.x+m.cmenu.w || msg.Y < m.cmenu.y && !small(w, m.height) {
		m.closeConnMenu() // a tap beside the menu closes it
	}
	return nil
}

// connAct does one of the menu's actions, on the chip's target.
func (m *model) connAct(act string, n int) tea.Cmd {
	c := m.shell.active
	switch act {
	case "connect":
		m.closeConnMenu()
		return m.openPicker()
	case "retry":
		if c != nil {
			return m.connectConn(c)
		}
		return nil
	case "login":
		m.closeConnMenu()
		return m.openLogin()
	case "agents":
		m.closeConnMenu()
		return m.openAgents()
	case "switch":
		if o := m.connByID(n); o != nil {
			m.closeConnMenu()
			return m.openTarget(o)
		}
		return nil
	case "open-scan":
		m.closeConnMenu()
		return func() tea.Msg { return openScanMsg{n} }
	}
	if c == nil {
		return nil
	}
	switch act {
	case "scan":
		m.closeConnMenu()
		if m.scanOn(c) {
			m.screen, m.dockFocus = screenScan, false
			return m.spinner.Tick
		}
		return m.scanConn(c)
	case "scan-running":
		m.closeConnMenu()
		m.screen, m.dockFocus = screenScan, false
		return m.spinner.Tick
	case "mql":
		m.closeConnMenu()
		return m.mqlOn(c)
	case "results":
		if s := m.connResults(c); s != nil {
			m.closeConnMenu()
			id := s.ID
			return func() tea.Msg { return openScanMsg{id} }
		}
	case "disconnect":
		m.closeConnMenu()
		m.askDisconnect(c)
	case "asset":
		if c.session == nil || n == c.session.Current() {
			m.closeConnMenu()
			return m.mqlOn(c)
		}
		return m.pickAsset(c, n)
	}
	return nil
}
