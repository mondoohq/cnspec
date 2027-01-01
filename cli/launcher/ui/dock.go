// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"regexp"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
	"go.mondoo.com/cnspec/reports/reportdoc"
)

// The chat dock fills home, and sits at the bottom of the results, a scan
// and a run's output, above the key help. Collapsed, it is a title rule with the agent picker
// and the prompt line, plus the last line of the answer when there is
// room. Expanded, it grows upward over half the screen with the
// conversation, scrollable, and the screen above stays visible; on a small
// screen it takes the whole screen. A finding the user asks about stays
// pinned at the top of the conversation.

// dockLayout is the dock as last drawn.
type dockLayout struct {
	y, h       int // rows on screen
	hits       []hit
	transcript [2]int // rows of the conversation, relative to the top
}

// dockTitle is the dock's top rule: Ask · MQL, the active one in the
// accent, then expand or collapse on the right; "‹ Back" first when it
// fills the screen. The agent is a setting: the target menu names it.
func (m *model) dockTitle(w int, full bool) (string, []hit) {
	a := m.agent
	focused := m.inputFocus()
	rule := styleBorder
	if focused {
		rule = styleAccent
	}
	var hits []hit
	x := 0
	line := ""
	add := func(s string, st func(...string) string, act string) {
		width := ansi.StringWidth(s)
		if act != "" {
			hits = append(hits, hit{0, x, x + width, act})
		}
		line += st(s)
		x += width
	}
	home := m.screen == screenHome
	add("─ ", rule.Render, "")
	if full && a.expanded && !home {
		add(headerBack, styleTitle.Render, "collapse")
		add(" · ", styleDim.Render, "")
	}
	switch {
	case a.none(): // MQL, and the invite to ask
		add("MQL", styleAccent.Bold(true).Render, "mql")
		if t := m.targetName(); t != "" && !home {
			add(" ▸ "+t, styleDim.Render, "")
		}
		add(" · ", rule.Render, "")
		add("Connect an agent ›", styleDim.Render, "agents")
	case a.mql:
		add("Ask", styleDim.Render, "ask")
		add(" · ", rule.Render, "")
		add("MQL ▸", styleAccent.Render, "mql")
		if t := m.targetName(); t != "" && !home {
			act := ""
			if len(m.openConns()) > 1 {
				act, t = "next-conn", t+" ⇄"
			}
			add(" "+t, styleDim.Render, act)
		}
	default:
		add("Ask", styleAccent.Bold(true).Render, "ask")
		add(" · ", rule.Render, "")
		add("MQL", styleDim.Render, "mql")
	}
	if label := string(m.mode()) + " mode"; !a.none() && w >= 50 {
		st := styleDim.Render
		if m.mode() == mqlshell.ModeApprove {
			st = styleAccent.Render
		}
		add(" · ", rule.Render, "")
		add(label, st, "switch-mode")
	}
	add(" ", rule.Render, "")
	right := " ▴ expand "
	if a.expanded {
		right = " ▾ collapse "
	}
	if full && a.expanded || home {
		right = ""
	}
	via := "" // the agent is named in the target menu
	fill := w - x - ansi.StringWidth(right) - ansi.StringWidth(via) - 1
	if fill < 1 {
		via = ""
		fill = w - x - ansi.StringWidth(right) - 1
	}
	if fill < 1 {
		right, fill = "", max(w-x, 0)
	}
	line += rule.Render(strings.Repeat("─", fill))
	x += fill
	if via != "" {
		add(via, styleDim.Render, "agents")
	}
	if right != "" {
		act := "expand"
		if a.expanded {
			act = "collapse"
		}
		hits = append(hits, hit{0, x, x + ansi.StringWidth(right), act})
		line += styleAccent.Render(right) + rule.Render("─")
	}
	return ansi.Truncate(line, w, ""), hits
}

// dockInput is the prompt line with Send, or Stop while the agent answers,
// at the right; it returns the line and the hit of that button.
func (m *model) dockInput(w int, y int) ([]string, hit) {
	a := m.agent
	button, act := "Send ›", "send"
	switch {
	case a.mql:
		button = "Run ›"
	case a.busy:
		button, act = "■ Stop", "stop"
	}
	room := dockRoom(w)
	bw := ansi.StringWidth(button) + 2
	var out []string
	switch {
	case a.input != "":
		out = m.inputLines(room)
	case m.inputFocus() && (m.screen != screenHome || m.homeFocus == homeInput):
		out = []string{styleSelect.Render(" ") + styleDim.Render(" "+ansi.Truncate(m.dockPlaceholder(), max(room-2, 0), "…"))}
	case m.dockFocus: // the focus is on a quick action or the chip: no cursor
		out = []string{styleDim.Render("  " + ansi.Truncate(m.dockPlaceholder(), max(room-2, 0), "…"))}
	default:
		hint := " (tab)"
		if small(m.frameSize()) {
			hint = "" // a phone taps the prompt
		}
		out = []string{styleDim.Render(ansi.Truncate(m.dockPlaceholder()+hint, max(room, 0), "…"))}
	}
	for i := range out {
		lead := "   "
		if i == 0 {
			lead = styleAccent.Render(" › ")
		}
		out[i] = lead + out[i]
	}
	last := len(out) - 1
	line := out[last]
	pad := max(w-ansi.StringWidth(line)-bw, 1)
	bs := styleButton
	if act == "send" && strings.TrimSpace(a.input) != "" {
		bs = stylePrimary
	}
	line += strings.Repeat(" ", pad) + bs.Render(button)
	x := ansi.StringWidth(line) - bw
	out[last] = ansi.Truncate(line, w, "")
	return out, hit{y + last, x, x + bw, act}
}

// dockRoom is the input's room on the prompt line, w wide: the lead, the
// button and a space before it come off. The button is as wide as its
// widest label.
func dockRoom(w int) int { return w - (ansi.StringWidth("■ Stop") + 2) - 4 }

// inputScroll is where the prompt line starts drawing, for the cursor at
// col: from 0 until the cursor would leave the room.
func inputScroll(col, room int) int {
	if col >= room-1 {
		return col - (room - 2)
	}
	return 0
}

// maxInputLines is how many lines of a long input the dock shows.
const maxInputLines = 5

// inputLines draws the input, room wide a line, with the cursor when the
// dock has the focus: the lines around the cursor, each scrolled to show
// it.
func (m *model) inputLines(room int) []string {
	a := m.agent
	cur := a.cursor()
	lines := strings.Split(a.input, "\n")
	at, col := 0, cur
	for i, l := range lines {
		n := len([]rune(l))
		if col <= n {
			at = i
			break
		}
		col -= n + 1
	}
	from := max(0, min(at-maxInputLines+1, len(lines)-maxInputLines))
	to := min(len(lines), from+maxInputLines)
	var out []string
	mql := a.mql && !strings.HasPrefix(a.input, "/")
	for i := from; i < to; i++ {
		r := []rune(lines[i])
		var styles []*lipgloss.Style
		if mql {
			styles = mqlStyles(lines[i])
		}
		c := -1
		if i == at && m.inputFocus() && m.homeFocus == homeInput {
			c = col
		}
		start := inputScroll(c, room)
		if c < 0 && len(r) > room {
			start = len(r) - room + 1
		}
		var b strings.Builder
		if start > 0 {
			b.WriteString(styleDim.Render("…"))
			start++
		}
		for j := start; j < len(r) && ansi.StringWidth(b.String()) < room; j++ {
			if j == c {
				b.WriteString(styleSelect.Render(string(r[j])))
			} else if styles != nil && styles[j] != nil {
				b.WriteString(styles[j].Render(string(r[j])))
			} else {
				b.WriteString(string(r[j]))
			}
		}
		if c == len(r) {
			ghost := []rune(m.ghost())
			switch {
			case len(ghost) > 0: // the top suggestion, dim after the cursor
				b.WriteString(styleSelect.Render(string(ghost[0])) + styleFaint.Render(string(ghost[1:])))
			default:
				b.WriteString(styleSelect.Render(" "))
			}
		}
		out = append(out, b.String())
	}
	return out
}

func (m *model) dockPlaceholder() string {
	a := m.agent
	if a.mql {
		switch c := m.shell.active; {
		case c == nil:
			return "MQL: connect a target first (ctrl+k, or /connect)"
		case c.connecting:
			return "connecting to " + m.targetName() + "…"
		}
		return "Query " + m.targetName() + " with MQL, e.g. packages { name }"
	}
	switch {
	case a.finding != nil:
		return "ask about this finding…"
	case len(a.entries) > 0:
		return "ask a follow-up…"
	case m.shell.active != nil:
		return "Ask about " + m.targetName() + "…"
	}
	return "Ask cnspec…"
}

// dockStatus is the line above the prompt when collapsed: the agent's state
// or the last line of its answer.
func (m *model) dockStatus(w int) string {
	a := m.agent
	switch {
	case a.starting:
		return styleDim.Render(" starting…")
	case a.busy:
		if last := lastLine(a); last != "" {
			return styleDim.Render(ansi.Truncate(" … "+last, w, "…"))
		}
		return styleDim.Render(" answering…")
	}
	if last := lastLine(a); last != "" {
		return styleDim.Render(ansi.Truncate(" "+last, w, "…"))
	}
	return ""
}

// lastLine is the last non-empty line of the conversation, as plain text;
// it is drawn again only when the conversation grew or its last entry
// changed.
func lastLine(a *agentUI) string {
	key := lastKey{n: a.base + len(a.entries)}
	if len(a.entries) > 0 {
		key.text = a.entries[len(a.entries)-1].text
	}
	if a.last.key == key && a.last.ok {
		return a.last.line
	}
	line := findLastLine(a)
	a.last = lastMemo{key: key, line: line, ok: true}
	return line
}

type lastKey struct {
	n    int
	text string
}

type lastMemo struct {
	key  lastKey
	line string
	ok   bool
}

func findLastLine(a *agentUI) string {
	for i := len(a.entries) - 1; i >= 0; i-- {
		e := a.entries[i]
		if e.kind == chatUser || e.kind == chatThought {
			continue
		}
		text := e.text
		if e.kind == chatAgent {
			text = renderMarkdown(text, 200)
		}
		lines := strings.Split(strings.TrimSpace(ansi.Strip(text)), "\n")
		for j := len(lines) - 1; j >= 0; j-- {
			if l := strings.TrimSpace(lines[j]); l != "" {
				return l
			}
		}
	}
	return ""
}

// pinned is the finding the conversation is about, in one line.
func pinned(c *agent.CheckData, w int) string {
	st := outcomeStyleOf(c.Outcome).Bold(true)
	line := " " + st.Render(checkIcon(c.Outcome)+" "+c.Outcome.Label()) + "  "
	if c.Outcome == reportdoc.OutcomeFail {
		label := strings.ToUpper(c.SeverityName())
		line += sevStyle(label).Render(label) + "  "
	}
	line += styleStrong.Render(c.Title())
	if c.Asset != "" {
		line += styleDim.Render("  on " + nameLine(c.Asset))
	}
	return ansi.Truncate(line, w, "…")
}

// dockView draws the dock for a screen of w×h; the key help goes under it.
// dockView is the dock in a rounded box as wide as the screen: the top
// rule with Ask · MQL, what the dock shows, the prompt with its button on
// the right, and a bottom rule. The border is the accent while the dock
// has the focus.
func (m *model) dockView(w, h int) ([]string, dockLayout) {
	lines, d := m.dockBody(w, w-2, h)
	border := styleBorder
	if m.inputFocus() || m.drag == "dock" {
		border = styleAccent
	}
	for i, l := range lines {
		if i == 0 { // the title fills the top rule, corner to corner
			lines[i] = border.Render("╭") + fitRule(l, w-2, border) + border.Render("╮")
			continue
		}
		pad := strings.Repeat(" ", max(w-2-ansi.StringWidth(l), 0))
		lines[i] = border.Render("│") + ansi.Truncate(l, w-2, "") + pad + border.Render("│")
	}
	lines = append(lines, border.Render("╰"+strings.Repeat("─", max(w-2, 0))+"╯"))
	for i := range d.hits {
		d.hits[i].x0++
		d.hits[i].x1++
	}
	d.h = len(lines)
	return lines, d
}

// overMenu draws the slash menu or the completions over the transcript's
// rows right above the prompt's rule, rows its room: the transcript keeps
// its layout and scroll. The completions cover only their own cells,
// starting at the word they complete; the menu covers whole rows. Taps
// under it go to it.
func (m *model) overMenu(lines []string, hits []hit, tr [2]int, w, rows int) ([]string, []hit) {
	rows = min(rows, tr[1]-tr[0])
	var menu []string
	var menuHits []hit
	sug := !m.menuOpen()
	if sug {
		menu, menuHits = m.suggestView(w, rows)
	} else {
		menu, menuHits = m.menuView(w, rows)
	}
	top := tr[1] - len(menu)
	spans := make([][2]int, len(menu))
	for i := range menu {
		spans[i] = [2]int{0, w}
		if sug {
			for _, ht := range menuHits {
				if ht.y == i {
					spans[i] = [2]int{ht.x0, ht.x1}
				}
			}
		}
		over := ansi.TruncateLeft(menu[i], spans[i][0], "")
		lines[top+i] = spliceCells(lines[top+i], over, spans[i][0], w)
	}
	kept := hits[:0]
	for _, ht := range hits {
		if i := ht.y - top; i >= 0 && i < len(menu) && ht.x0 < spans[i][1] && ht.x1 > spans[i][0] {
			continue // under the menu
		}
		kept = append(kept, ht)
	}
	for _, ht := range menuHits {
		ht.y += top
		kept = append(kept, ht)
	}
	return lines, kept
}

// fitRule makes a box's title line exactly w wide: cut, or continued
// with the rule.
func fitRule(l string, w int, border lipgloss.Style) string {
	l = ansi.Truncate(l, w, "")
	return l + border.Render(strings.Repeat("─", max(w-ansi.StringWidth(l), 0)))
}

// dockBody is the inside of the dock, w wide on a screen outer wide.
func (m *model) dockBody(outer, w, h int) ([]string, dockLayout) {
	a := m.agent
	full := small(outer, h)
	var d dockLayout
	title, hits := m.dockTitle(w, full)
	lines := []string{title}
	d.hits = hits
	// the slash menu sits right above the prompt
	var menu []string
	var menuHits []hit
	switch {
	case m.menuOpen():
		menu, menuHits = m.menuView(w, menuHeight(outer, h))
	case m.suggestOpen():
		menu, menuHits = m.suggestView(w, menuHeight(outer, h))
	}
	addMenu := func(lines []string, hits []hit) ([]string, []hit) {
		for _, ht := range menuHits {
			ht.y += len(lines)
			hits = append(hits, ht)
		}
		return append(lines, menu...), hits
	}

	k := a.asking()
	home := m.screen == screenHome
	if !m.chatOpen() {
		if !full || k != nil || tall(outer, h) {
			if k != nil {
				al, ah := m.askView(w, max(h/2, 6))
				for _, ht := range ah {
					ht.y += len(lines)
					d.hits = append(d.hits, ht)
				}
				lines = append(lines, al...)
			} else if st := m.dockStatus(w); st != "" && menu == nil {
				lines = append(lines, st)
			}
		}
		if k == nil {
			lines, d.hits = addMenu(lines, d.hits)
			if ol, oh, ok := m.offerLine(w); ok {
				for _, ht := range oh {
					ht.y = len(lines)
					d.hits = append(d.hits, ht)
				}
				lines = append(lines, ol)
			}
			in, ht := m.dockInput(w, len(lines))
			lines = append(lines, in...)
			d.hits = append(d.hits, ht)
		}
		d.h = len(lines)
		return lines, d
	}

	total := h // the key help stays, when it is shown
	if footerShown(h) {
		total--
	}
	switch {
	case home:
		total = h // home is the chat: it fills the body it is given
	case !full:
		total = max(h*55/100, 10)
		if m.dockFrac > 0 { // the height the user dragged it to
			total = clampDock(int(m.dockFrac*float64(h)+0.5), h)
		}
	}
	total-- // the box's bottom rule
	if a.finding != nil {
		lines = append(lines, pinned(a.finding, w), styleBorder.Render(" "+strings.Repeat("┄", max(w-2, 0))))
	}
	var bottom []string
	var bottomHits []hit
	if k != nil {
		bottom, bottomHits = m.askView(w, max(total-len(lines)-3, 4))
		bottom = append([]string{styleBorder.Render(" " + strings.Repeat("─", max(w-2, 0)))}, bottom...)
		for i := range bottomHits {
			bottomHits[i].y++
		}
	} else {
		bottom = []string{styleBorder.Render(" " + strings.Repeat("─", max(w-2, 0)))}
		if ol, oh, ok := m.offerLine(w); ok {
			for _, ht := range oh {
				ht.y = len(bottom)
				bottomHits = append(bottomHits, ht)
			}
			bottom = append(bottom, ol)
		}
		in, ht := m.dockInput(w, len(bottom))
		bottom, bottomHits = append(bottom, in...), append(bottomHits, ht)
	}
	room := max(total-len(lines)-len(bottom), 1) // the menu lies over the transcript
	tr, trHits := a.transcript(w - 2)
	if a.follow && a.selAt >= 0 { // the selected step in view
		a.follow = false
		if end := len(tr) - a.scroll; a.selAt < end-room {
			a.scroll = len(tr) - a.selAt - room
		} else if a.selAt+2 >= end {
			a.scroll = max(len(tr)-a.selAt-3, 0)
		}
	}
	maxScroll := max(len(tr)-room, 0)
	a.scroll = min(a.scroll, maxScroll)
	end := len(tr) - a.scroll
	start := max(end-room, 0)
	d.transcript = [2]int{len(lines), len(lines) + room}
	// the newest lines sit on the prompt, as in a chat
	for i := 0; i < room-(end-start); i++ {
		lines = append(lines, "")
	}
	for _, h := range trHits {
		if h.y >= start && h.y < end {
			d.hits = append(d.hits, hit{len(lines) + h.y - start, h.x0 + 1, h.x1 + 1, h.act})
		}
	}
	for i, l := range tr[start:end] {
		lead := " "
		if start+i == a.selAt { // the selected step, in the gutter
			lead = styleAccent.Render("▌")
		}
		lines = append(lines, lead+l)
	}
	// nothing said yet: what the dock can do. Once the chat has an entry,
	// a scan's included, it keeps the conversation: the session's scans
	// stay in the target menu and /results
	quiet := len(tr) == 0
	if free := room - len(tr) - min(len(tr), 1); quiet && !a.busy && free >= min(room, 6) && a.scroll == 0 {
		es, eh := m.emptyState(w)
		if home {
			es, eh = m.homeEmpty(w, free)
		}
		es = es[:min(len(es), free)]
		top := len(lines) - room + max((free-len(es))/2, 0)
		for i, l := range es {
			if top+i < len(lines) {
				lines[top+i] = l
			}
		}
		for _, ht := range eh {
			ht.y += top
			d.hits = append(d.hits, ht)
		}
	}
	if a.scroll > 0 || start > 0 {
		more := ""
		if start > 0 {
			more += "↑"
		}
		if a.scroll > 0 {
			more += "↓ end"
			d.hits = append(d.hits, hit{len(lines) - 1, w - 8, w, "end"})
		}
		last := ansi.Truncate(lines[len(lines)-1], w-8, "")
		lines[len(lines)-1] = last + strings.Repeat(" ", max(w-8-ansi.StringWidth(last), 0)) + styleDim.Render(ansi.Truncate(" "+more, 8, ""))
	}
	if k == nil && menu != nil {
		lines, d.hits = m.overMenu(lines, d.hits, d.transcript, w, menuHeight(outer, h))
	}
	for _, ht := range bottomHits {
		ht.y += len(lines)
		d.hits = append(d.hits, ht)
	}
	lines = append(lines, bottom...)
	d.h = len(lines)
	return lines, d
}

// emptyState is what an empty conversation shows, centered: what to ask,
// the slash commands and MQL, each a tap target. Hits are relative to its
// first line.
func (m *model) emptyState(w int) ([]string, []hit) {
	parts := []struct{ text, act string }{
		{"Ask cnspec", "ask"},
		{"/ for commands", "slash"},
		{"MQL to query live", "mql"},
	}
	sep := " · "
	total := 0
	for i, p := range parts {
		if i > 0 {
			total += ansi.StringWidth(sep)
		}
		total += ansi.StringWidth(p.text)
	}
	var lines []string
	var hits []hit
	if total <= w-2 {
		x := (w - total) / 2
		line := strings.Repeat(" ", x)
		for i, p := range parts {
			if i > 0 {
				line += styleDim.Render(sep)
				x += ansi.StringWidth(sep)
			}
			pw := ansi.StringWidth(p.text)
			line += styleAccent.Render(p.text)
			hits = append(hits, hit{0, x, x + pw, p.act})
			x += pw
		}
		return []string{line}, hits
	}
	for i, p := range parts {
		t := ansi.Truncate(p.text, w-2, "…")
		x := (w - ansi.StringWidth(t)) / 2
		lines = append(lines, strings.Repeat(" ", x)+styleAccent.Render(t))
		hits = append(hits, hit{i, x, x + ansi.StringWidth(t), p.act})
	}
	return lines, hits
}

// dockHelp is the key help while the dock has focus.
func (m *model) dockHelp(w int) string {
	a := m.agent
	var keys []keyHelp
	switch {
	case m.menuOpen():
		keys = []keyHelp{{"enter", "run", 10}, {"tab", "complete", 9}, {"↑↓", "select", 8}}
		return helpLine(append(keys, m.escHelp()...), w, small(w, m.height))
	case m.suggestOpen():
		keys = []keyHelp{{"tab", "complete", 10}, {"↑↓", "select", 8}}
		return helpLine(append(keys, m.escHelp()...), w, small(w, m.height))
	case a.asking() != nil:
		k := a.asking()
		label := k.no
		if k.onYes {
			label = k.yes
		}
		keys = []keyHelp{{"enter", strings.ToLower(label), 10}, {"tab", "next", 9}}
		if k.policy && m.showsPolicy() {
			keys = append(keys, keyHelp{"pgup/pgdn", "policy", 7})
		} else if k.policy {
			keys = append(keys, keyHelp{"v", "policy", 7})
		}
		return helpLine(append(keys, m.escHelp()...), w, small(w, m.height))
	case m.paneKeys():
		return m.detailsHelp(w)
	case a.selected() >= 0 && a.input == "":
		esc := keyHelp{"esc", "unselect", 7}
		if m.details != nil {
			esc.desc = "close" // the pane first
		}
		keys = []keyHelp{{"enter", "details", 10}, {"alt+↑↓", "step", 8}, esc}
		return helpLine(append(keys, keyHelp{"ctrl+c", "quit", 4}), w, small(w, m.height))
	case a.busy:
		keys = []keyHelp{{"ctrl+c", "stop", 10}}
	case m.screen == screenHome && m.homeFocus != homeInput:
		keys = []keyHelp{{"enter", "open", 10}, {"←→", "choose", 7}, {"tab", "next", 6}, {"esc", "input", 8}}
		return helpLine(append(keys, keyHelp{"ctrl+c", "quit", 4}), w, small(w, m.height))
	case a.mql:
		keys = []keyHelp{{"enter", "run", 10}, {modeKey(m.screen), "ask", 6}}
	default:
		keys = []keyHelp{{"enter", "send", 10}, {modeKey(m.screen), "MQL", 6}}
	}
	keys = append(keys, m.escHelp()...)
	switch {
	case m.screen == screenHome:
		if a.input == "" {
			keys = append(keys, m.resume()...)
		}
		keys = append(keys, keyHelp{"ctrl+k", "connections", 8}, keyHelp{"pgup/pgdn", "scroll", 5})
	case a.expanded:
		keys = append(keys, keyHelp{"pgup/pgdn", "scroll", 7})
	default:
		keys = append(keys, keyHelp{"ctrl+e", "expand", 8})
	}
	if m.screen != screenHome {
		keys = append(keys, keyHelp{"tab", "next", 5})
	}
	if !a.busy {
		keys = append(keys, keyHelp{"ctrl+c", "quit", 4})
	}
	return helpLine(append(keys, selectHelp), w, small(w, m.height))
}

// withDock lays the dock under a screen whose last line is its key help.
// content renders the screen at the height it is given.
func (m *model) withDock(w, h int, content func(h int) []string) string {
	foot := 0
	if footerShown(h) {
		foot = 1
	}
	dock, d := m.dockView(w, h)
	dock = fit(dock, w, min(len(dock), h-foot))
	var out []string
	help := ""
	if m.agent.expanded && small(w, h) {
		help = m.dockHelp(w)
	} else {
		lines := fit(content(h-len(dock)), w, h-len(dock))
		if foot == 1 {
			help = lines[len(lines)-1]
			lines = lines[:len(lines)-1]
		}
		out = lines
		if m.dockFocus {
			help = m.dockHelp(w)
		}
	}
	d.y = len(out)
	m.dock = d
	out = append(out, dock...)
	if foot == 1 {
		out = append(out, help)
	}
	return strings.Join(fit(out, w, h), "\n")
}

// toggleDock expands or collapses the dock, and focuses it when expanded.
func (m *model) toggleDock() {
	a := m.agent
	a.expanded = !a.expanded
	if a.expanded {
		m.dockFocus = true
	}
}

// send sends what the user typed in the dock.
func (m *model) send() tea.Cmd {
	a := m.agent
	text := strings.TrimSpace(a.input)
	a.remember(text)
	if strings.HasPrefix(text, "/") && len(text) > 1 {
		return m.slash(text)
	}
	if src, ok := strings.CutPrefix(text, ">"); ok || (a.mql && text != "") {
		if !ok {
			src = text
		}
		if hint := shellBuiltin(src); hint != "" { // cnspec shell's words: a hint, no compile error
			a.input = ""
			m.note(hint)
			a.expanded = a.expanded || !small(m.frameSize())
			return nil
		}
		a.input, a.expanded, m.dockFocus = "", true, true
		return m.query(pendingQuery{src: strings.TrimSpace(src)})
	}
	if text == "" || a.busy {
		return nil
	}
	if m.isMQL(text) { // MQL typed to ask: run it, and offer to ask instead
		a.input, a.expanded, m.dockFocus = "", true, true
		cmd := m.query(pendingQuery{src: text})
		a.entries = append(a.entries, chatEntry{kind: chatAsMQL, text: text})
		return cmd
	}
	if a.none() {
		return m.openAgents() // what was typed waits in the prompt
	}
	if c := m.checkOnScreen(); c != nil && !sameCheck(a.finding, c) {
		a.input = ""
		return m.askFinding(c, text) // the question is about the check selected
	}
	a.input = ""
	if len(a.entries) == 0 {
		a.finding = nil
	}
	a.expanded, m.dockFocus = true, true
	a.entries = append(a.entries, chatEntry{kind: chatUser, text: text})
	return a.ask(m.withTarget(text))
}

// shellBuiltin is the hint for a word cnspec shell runs itself (help,
// clear, exit, quit), typed as MQL: here they are commands.
func shellBuiltin(src string) string {
	word := strings.ToLower(strings.TrimSpace(src))
	switch {
	case word == "help" || strings.HasPrefix(word, "help "):
		return "Use /help, /clear, /quit: /help mql lists the resources, /help <resource> its fields"
	case word == "clear", word == "exit", word == "quit":
		return "Use /help, /clear, /quit"
	}
	return ""
}

// clearChat clears the chat, as cnspec shell's clear clears the screen;
// the agent keeps the conversation.
func (m *model) clearChat() {
	a := m.agent
	a.base += len(a.entries)
	a.entries, a.scroll = nil, 0
	m.details, m.paneFocus = nil, false
}

// toggleMQL switches the dock between asking the agent and MQL; without
// an agent it stays in MQL and says how to connect one.
func (m *model) toggleMQL() {
	a := m.agent
	if a.none() {
		a.mql = true
		m.note("to ask in your own words, connect an agent: /agent shows how")
		return
	}
	a.mql = !a.mql
}

// chatOpen tells whether the chat shows its conversation: always on home,
// elsewhere when expanded.
func (m *model) chatOpen() bool {
	return m.screen == screenHome || m.agent.expanded
}

// switchNext asks the next agent found, or shows the agents when there is
// no other.
func (m *model) switchNext() tea.Cmd {
	a := m.agent
	if len(a.found) < 2 {
		return m.openAgents()
	}
	next := a.found[(a.pick+1)%len(a.found)]
	return m.switchAgent(next.ID)
}

// checkOnScreen is the check open in the details pane, or nil.
func (m *model) checkOnScreen() *agent.CheckData {
	if p := m.details; p != nil && p.scan != nil && p.scan.check >= 0 {
		return p.selectedCheck()
	}
	return nil
}

// sameCheck tells whether a and b are the same check on the same asset.
func sameCheck(a, b *agent.CheckData) bool {
	return a != nil && b != nil && a.MRN() == b.MRN() && a.AssetMrn == b.AssetMrn
}

// askFinding opens the dock on a check and asks about it.
func (m *model) askFinding(c *agent.CheckData, question string) tea.Cmd {
	a := m.agent
	if a.none() {
		return m.openAgents()
	}
	if a.busy { // one turn at a time: a second prompt would run beside it
		m.flashNote("the agent is still answering: ask again when it is done")
		return nil
	}
	a.finding, a.expanded, m.dockFocus = c, true, true
	if !a.noted {
		a.noted = true
		a.entries = append(a.entries, chatEntry{kind: chatNote,
			text: "This sends the finding's details, including its failing resources, to your coding agent (" + a.current().Name + ")."})
	}
	shown := question
	if shown == "" {
		shown = agent.DefaultQuestion
	}
	a.entries = append(a.entries, chatEntry{kind: chatUser, text: shown + "\n" + styleDim.Render("about: "+c.Title())})
	return a.ask(m.withTarget(agent.FindingPrompt(c.Finding(), question)))
}

// updateDock handles a key while the dock has focus.
func (m *model) updateDock(key tea.KeyMsg) tea.Cmd {
	a := m.agent
	if m.menuOpen() {
		if cmd, ok := m.menuKey(key); ok {
			return cmd
		}
	}
	if cmd, ok := m.suggestKey(key); ok {
		return cmd
	}
	switch key.String() {
	case "ctrl+t":
		m.toggleMQL()
		return nil
	case "enter":
		if a.mql && !strings.HasPrefix(a.input, "/") && a.cursor() == len([]rune(a.input)) {
			// a block left open goes on on a new line, as in cnspec shell
			if indent, ok := mqlshell.Incomplete(a.input); ok && strings.TrimSpace(a.input) != "" {
				a.insert([]rune(a.input), a.cursor(), []rune("\n"+strings.Repeat("  ", indent)))
				return nil
			}
		}
		return m.send()
	case "ctrl+l":
		m.clearChat()
		return nil
	case "ctrl+r": // with text typed: search what was sent (empty: ui's resume)
		if !a.searchHistory() {
			m.note("nothing sent this session holds " + strconv.Quote(a.in.search))
		}
		return nil
	case "pgup", "pgdown":
		if !m.chatOpen() {
			return nil // a collapsed dock shows no conversation to scroll
		}
		if key.String() == "pgup" {
			a.scroll += max(m.height/4, 1)
		} else {
			a.scroll = max(a.scroll-max(m.height/4, 1), 0)
		}
		return nil
	}
	if key.String() == "?" && a.input == "" { // as in cnspec shell: help
		a.setInput([]rune("/help"), len("/help"))
		a.menuSel, a.menuClosed = 0, false
		return nil
	}
	if _, changed := a.editInput(key); changed {
		a.menuSel, a.menuClosed = 0, false
		return m.askComplete()
	}
	return nil
}

// dockMouse handles a tap or the wheel on the dock.
func (m *model) dockMouse(msg tea.MouseMsg) tea.Cmd {
	a, d := m.agent, m.dock
	y := msg.Y - d.y
	if step := wheel(msg); step != 0 {
		switch {
		case a.asking() != nil: // scrolls from its top, the chat from its end
			a.scroll = max(a.scroll+3*step, 0)
		case m.chatOpen():
			a.scroll = max(a.scroll-3*step, 0)
		case step < 0 && len(a.entries) > 0 && !small(m.frameSize()):
			a.expanded = true // the wheel up on the collapsed chat shows its history
		}
		return nil
	}
	if !isClick(msg) {
		return nil
	}
	m.dockFocus = true
	h, ok := hitAt(d.hits, msg.X, y)
	if !ok {
		return nil
	}
	switch act, n := h.arg(); act {
	case "sugg":
		m.acceptSuggestion(n)
	case "menu":
		if items := a.menuItems(); n < len(items) {
			a.menuSel = n
			return m.choose(items[n])
		}
	case "details", "open":
		if e := a.entry(n); e != nil {
			e.open = !e.open
		}
	case "step":
		m.openDetails(n)
	case "ask-show":
		if k := a.asking(); k != nil && k.id == n {
			m.viewPolicy(k)
		}
	case "ask-yes", "ask-no":
		return m.askTap(n, act == "ask-yes")
	case "offer":
		return m.takeOffer(n)
	case "ask-instead":
		if e := a.entry(n); e != nil {
			return m.askInstead(e.text)
		}
	case "agents":
		return m.openAgents()
	case "home-scan", "home-mql", "connect", "conn-menu", "open-scan", "home-check":
		return m.homeAct(act, n)
	case "scan-stop", "scan-details", "open-run":
		return m.scanLogAct(act, n)
	case "sudo":
		return m.reconnectSudo()
	case "restart":
		return a.restart()
	case "switch":
		return m.switchNext()
	case "expand", "collapse":
		m.toggleDock()
	case "mode":
		m.toggleMQL()
	case "switch-mode":
		if m.mode() == mqlshell.ModeAuto {
			m.setMode(mqlshell.ModeApprove)
		} else {
			m.setMode(mqlshell.ModeAuto)
		}
	case "ask":
		a.mql = false
	case "next-conn":
		m.nextConn()
	case "slash":
		a.input, a.menuSel, a.menuClosed = "/", 0, false
	case "mql":
		a.mql = true
	case "send":
		return m.send()
	case "stop":
		if a.session != nil {
			a.session.Cancel()
		}
		a.stopStart()
	case "end":
		a.scroll = 0
	}
	return nil
}

// askInstead sends text that ran as MQL to the agent after all.
func (m *model) askInstead(text string) tea.Cmd {
	a := m.agent
	if a.none() {
		a.input = text
		return m.openAgents()
	}
	if a.busy {
		a.input = text // for when the turn ends
		return nil
	}
	a.mql, a.expanded, m.dockFocus = false, true, true
	a.entries = append(a.entries, chatEntry{kind: chatUser, text: text})
	return a.ask(m.withTarget(text))
}

// reconnectSudo opens this computer's form with sudo, to connect again.
func (m *model) reconnectSudo() tea.Cmd {
	for _, c := range m.shell.conns {
		if c.local {
			conn := c.cmd.conn
			return func() tea.Msg {
				return openFormMsg{conn: conn, values: map[string]string{"sudo": "true"}, connect: true}
			}
		}
	}
	return nil
}

// mqlSyntax are signs of MQL rather than a sentence.
var mqlSyntax = regexp.MustCompile(`[{}()\[\]]|==|!=|\.[A-Za-z_]`)

// isMQL tells whether text typed to ask is MQL: it has MQL's syntax, is no
// question, and compiles. Anything in doubt goes to the agent.
func (m *model) isMQL(text string) bool {
	if strings.HasSuffix(text, "?") || !mqlSyntax.MatchString(text) {
		return false
	}
	compiles := m.shell.compiles
	if compiles == nil {
		compiles = mqlshell.Compiles
	}
	return compiles(text)
}

// agentLabel names an agent as the target menu does: "claude", or
// "ollama · qwen3:4b" for a model server.
func agentLabel(f agent.Found) string {
	bin := f.Bin
	if bin == "" || f.LLM != nil {
		bin = f.ID
	}
	switch {
	case f.LLM != nil:
		bin += " · " + f.LLM.Model
	case f.Model != "":
		bin += " · " + f.Model
	}
	return bin
}
