// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"go.mondoo.com/cnspec/internal/csvcell"
)

// The details pane shows one step of the chat in full: a query with its
// whole result (a table for lists, a tree with foldable nodes, or the raw
// JSON), a scan, a connection or the agent's tool calls. On home at 120
// columns and more it sits right of the chat, with a border to drag;
// narrower, or under another screen, it covers the screen with ‹ Back.
// alt+↑↓ select a step in the chat and the pane follows; enter or a tap
// on Details › opens it. Its body is built once per width and setting, so
// scrolling only slices lines.

// detailPane is the open pane.
type detailPane struct {
	entry  int // the step, by absolute index
	builtW int // the width the body was last built for
	cur    int // the cursor, a line of the body
	top    int // the first body line shown
	raw    bool
	// sortCol is the table's sort column, -1 for the result's order
	sortCol int
	desc    bool
	filter  string
	editing bool         // the filter takes the keys
	folded  map[int]bool // the tree's folded nodes, by line of the whole tree

	built   string   // what body was built for
	body    []string // the lines, styled
	node    []int    // per body line: its line in the whole tree, -1 if none
	cols    []string // the table's columns, when it is one
	rows    [][]string
	bodyH   int // body lines shown at the last draw
	hits    []hit
	x0, y0  int  // where the pane was drawn on screen
	overlay bool // drawn over the whole screen
	// scan is the pane's state on a scan step (scanpane.go)
	scan *scanPane
	// pol is the policy the body shows; moved is set once the user moved in it
	pol   *policyView
	moved bool
}

// detailsMinWidth is the screen width from which the pane sits beside the
// chat.
const detailsMinWidth = 120

// maxDetailLines caps the body built for a result.
const maxDetailLines = 20000

// paneSplit tells whether the pane sits beside the chat.
func (m *model) paneSplit() bool {
	w, h := m.frameSize()
	return m.details != nil && m.screen == screenHome && w >= detailsMinWidth && !small(w, h)
}

// splitWidths are the chat's and the pane's widths side by side: together
// exactly w, each box with its own borders inside its width.
func (m *model) splitWidths(w int) (chat, pane int) {
	pane = m.paneWidth(w)
	return w - pane, pane
}

// paneWidth is the pane's width beside the chat.
func (m *model) paneWidth(w int) int {
	pw := w * 45 / 100
	if m.detailFrac > 0 {
		pw = int(m.detailFrac*float64(w) + 0.5)
	}
	return clampPane(pw, w)
}

func clampPane(pw, w int) int { return min(max(pw, 44), max(w-60, 44)) }

// steps are the chat's entries a pane can show, by absolute index.
func (a *agentUI) steps() []int {
	var out []int
	for i, e := range a.entries {
		switch e.kind {
		case chatMQL, chatScan, chatConnect, chatFinding, chatPolicy:
			out = append(out, a.base+i)
		case chatTool:
			if (i == 0 || a.entries[i-1].kind != chatTool) && len(toolGroup(a.registry, a.entries, i)) > 0 {
				out = append(out, a.base+i)
			}
		}
	}
	return out
}

// selected is the selected step, or -1.
func (a *agentUI) selected() int {
	for i, e := range a.entries {
		if e.sel {
			return a.base + i
		}
	}
	return -1
}

// selectStep marks step n (absolute) selected, -1 for none.
func (a *agentUI) selectStep(n int) {
	for i := range a.entries {
		a.entries[i].sel = a.base+i == n
	}
	a.follow = n >= 0
}

// moveStep selects the step before (step < 0) or after the selected one;
// with none selected, the last. The pane follows.
func (m *model) moveStep(step int) {
	a := m.agent
	steps := a.steps()
	if len(steps) == 0 {
		return
	}
	cur := a.selected()
	if m.details != nil && cur < 0 {
		cur = m.details.entry
	}
	i := slices.Index(steps, cur)
	switch {
	case i < 0:
		i = len(steps) - 1
	default:
		i = min(max(i+step, 0), len(steps)-1)
	}
	a.selectStep(steps[i])
	a.expanded = true
	if m.details != nil && m.details.entry != steps[i] {
		m.openDetails(steps[i])
		m.paneFocus = false
	}
}

// openDetails opens the pane on step n (absolute).
func (m *model) openDetails(n int) {
	if m.agent.entry(n) == nil {
		return
	}
	m.details = &detailPane{entry: n, sortCol: -1}
	m.agent.selectStep(n)
	// the focus stays where it was: the pane takes the keys after tab or a
	// tap inside it (or when it covers the screen)
}

// paneKeys tells whether the pane takes the keys: it has the focus, or it
// covers the screen. Then the input shows no cursor and the footer shows
// the pane's keys.
func (m *model) paneKeys() bool {
	return m.paneShown() && m.agent.asking() == nil && (m.paneFocus || !m.paneSplit())
}

// paneShown tells whether the pane is on screen: on home and the screens
// with the chat under them, never over a form, a menu or a panel, and not
// over the chat while it asks something (a confirm the pane started).
func (m *model) paneShown() bool {
	return m.details != nil && m.dockShown() && (m.agent.asking() == nil || m.paneSplit() || m.agent.asking().show)
}

// inputFocus tells whether the input has the keys: the dock has the focus
// and no pane or menu over it takes them. Only then does it show a cursor.
func (m *model) inputFocus() bool {
	return m.dockFocus && !m.paneKeys() && m.screen != screenConn
}

// focusPane gives the pane the keys, or the input.
func (m *model) focusPane(on bool) {
	m.paneFocus, m.dockFocus = on, !on
}

// closeDetails closes the pane; the step stays selected.
func (m *model) closeDetails() {
	if k := m.agent.asking(); k != nil {
		k.show = false
	}
	m.details = nil
	m.paneFocus = false
	m.dockFocus = true
}

// result is the step's query result as a list of flat rows, if it is one.
func tableOf(q *queryInfo) (cols []string, rows [][]string) {
	var v any
	if q == nil || json.Unmarshal([]byte(q.json), &v) != nil {
		return nil, nil
	}
	l, ok := v.([]any)
	if ok && len(l) == 1 { // a block's result: {"packages": [...]}
		if obj, ok := l[0].(map[string]any); ok && len(obj) == 1 {
			for _, inner := range obj {
				if il, ok := inner.([]any); ok {
					l = il
				}
			}
		}
	}
	if !ok || len(l) == 0 {
		return nil, nil
	}
	for _, row := range l {
		obj, ok := row.(map[string]any)
		if !ok {
			return nil, nil
		}
		for k, val := range obj {
			switch val.(type) {
			case map[string]any, []any:
				return nil, nil
			}
			if !slices.Contains(cols, k) {
				cols = append(cols, k)
			}
		}
	}
	cols = fieldOrder(cols, q.src)
	for _, row := range l {
		obj := row.(map[string]any)
		r := make([]string, len(cols))
		for i, c := range cols {
			if x := obj[c]; x != nil {
				r[i] = strings.Join(strings.Fields(clean(fmt.Sprint(x))), " ")
			}
		}
		rows = append(rows, r)
	}
	return cols, rows
}

// build makes the body for width w, unless it is built for it already.
func (p *detailPane) build(m *model, w int) {
	p.builtW = w
	a := m.agent
	e := a.entry(p.entry)
	if e == nil {
		p.body, p.node = []string{styleDim.Render("This step is gone.")}, []int{-1}
		return
	}
	if (e.kind == chatScan || e.kind == chatFinding) && p.scan == nil && e.ref != 0 {
		if s := m.scanByID(e.ref); s != nil && s.Report != nil {
			p.scan = newScanPane(s)
			if e.find != nil {
				_ = p.show(e.find.view) // checked when the agent asked
			}
		}
	}
	key := fmt.Sprintf("%d|%p|%d|%v|%d|%v|%q|%d|%s|%s|%p", w, e.q, len(p.folded), p.raw, p.sortCol, p.desc, p.filter, a.base, e.summary, e.status, e.pol)
	if sp := p.scan; sp != nil {
		key += fmt.Sprintf("|%v|%v|%d", sp.on, sp.group, sp.check)
	}
	if key == p.built {
		return
	}
	p.built = key
	p.body, p.node, p.cols, p.rows = nil, nil, nil, nil
	add := func(l string, node int) {
		if len(p.body) < maxDetailLines {
			p.body = append(p.body, l)
			p.node = append(p.node, node)
		}
	}
	text := func(s string, st func(...string) string) {
		for _, l := range strings.Split(strings.TrimRight(clean(s), "\n"), "\n") {
			for _, wl := range strings.Split(ansi.Wrap(l, w, " "), "\n") {
				if p.match(wl) {
					add(st(wl), -1)
				}
			}
		}
	}
	plain := func(s ...string) string { return strings.Join(s, "") }
	switch e.kind {
	case chatMQL:
		q := e.q
		switch {
		case q == nil && e.status == "failed":
			text(e.detail, styleError.Render)
		case q == nil:
			if n := a.entry(p.entry + 1); n != nil && n.kind == chatError {
				text(n.text, styleError.Render)
			} else {
				text(e.summary, styleDim.Render)
			}
		case p.raw:
			var b bytes.Buffer
			if json.Indent(&b, []byte(q.json), "", "  ") != nil {
				b.Reset()
				b.WriteString(q.json)
			}
			text(b.String(), plain)
		default:
			if cols, rows := tableOf(q); cols != nil {
				p.cols, p.rows = cols, rows
				p.buildTable(w, add)
				break
			}
			src := q.printed
			if strings.TrimSpace(src) == "" {
				var b bytes.Buffer
				if json.Indent(&b, []byte(q.json), "", "  ") == nil {
					src = b.String()
				} else {
					src = q.json
				}
			}
			p.buildTree(clean(src), w, add)
		}
	case chatScan, chatFinding:
		if p.scan != nil {
			p.buildScan(w, add)
			break
		}
		text(e.text, plain)
		if e.summary != "" {
			text(e.summary, plain)
		}
	case chatPolicy:
		if e.pol.err != nil {
			text("cnspec cannot add to this file: "+e.pol.err.Error(), styleError.Render)
			break
		}
		p.buildPolicy(e.pol, w, add)
	case chatConnect:
		text(e.text, plain)
		text(e.summary, styleDim.Render)
	case chatTool:
		i := p.entry - a.base
		for j := i; j < len(a.entries) && a.entries[j].kind == chatTool; j++ {
			st := "running"
			switch a.entries[j].status {
			case "completed":
				st = "done"
			case "failed":
				st = "did not work"
			}
			text(a.entries[j].text+" · "+st, plain)
		}
	}
	if len(p.body) == 0 {
		msg := "Nothing to show."
		if p.filter != "" {
			msg = "Nothing matches " + strconv.Quote(p.filter) + "."
		}
		add(styleDim.Render(msg), -1)
	}
	p.cur = min(p.cur, len(p.body)-1)
}

// match tells whether a line passes the filter.
func (p *detailPane) match(l string) bool {
	return p.filter == "" || strings.Contains(strings.ToLower(ansi.Strip(l)), strings.ToLower(p.filter))
}

// buildTable lays out the rows, sorted and filtered, as columns.
func (p *detailPane) buildTable(w int, add func(string, int)) {
	rows := p.rows
	if p.filter != "" {
		rows = nil
		for _, r := range p.rows {
			if p.match(strings.Join(r, " ")) {
				rows = append(rows, r)
			}
		}
	}
	if p.sortCol >= 0 && p.sortCol < len(p.cols) {
		rows = slices.Clone(rows)
		c := p.sortCol
		slices.SortStableFunc(rows, func(x, y []string) int {
			d := compareCell(x[c], y[c])
			if p.desc {
				d = -d
			}
			return d
		})
	}
	widths := make([]int, len(p.cols))
	for i, c := range p.cols {
		widths[i] = ansi.StringWidth(c) + 2 // room for the sort mark
	}
	for _, r := range rows {
		for i, c := range r {
			widths[i] = min(max(widths[i], ansi.StringWidth(c)), 40)
		}
	}
	for total := 0; ; total = 0 { // narrow the widest column until the table fits
		widest := 0
		for i, wd := range widths {
			total += wd + 2
			if wd > widths[widest] {
				widest = i
			}
		}
		if total-2 <= w || widths[widest] <= 6 {
			break
		}
		widths[widest]--
	}
	line := func(cells []string, st func(...string) string) string {
		var b strings.Builder
		for i, c := range cells {
			if i > 0 {
				b.WriteString("  ")
			}
			c = ansi.Truncate(c, widths[i], "…")
			b.WriteString(st(c) + strings.Repeat(" ", widths[i]-ansi.StringWidth(c)))
		}
		return ansi.Truncate(strings.TrimRight(b.String(), " "), w, "…")
	}
	head := slices.Clone(p.cols)
	if p.sortCol >= 0 && p.sortCol < len(head) {
		mark := " ↑"
		if p.desc {
			mark = " ↓"
		}
		head[p.sortCol] += mark
	}
	add(line(head, styleStrong.Render), -1)
	for _, r := range rows {
		add(line(r, func(s ...string) string { return strings.Join(s, "") }), -1)
	}
}

// compareCell orders numbers by value, the rest as text.
func compareCell(a, b string) int {
	x, errA := strconv.ParseFloat(a, 64)
	y, errB := strconv.ParseFloat(b, 64)
	if errA == nil && errB == nil {
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	}
	return strings.Compare(strings.ToLower(a), strings.ToLower(b))
}

// buildTree lays out printed text as a tree: a line that opens { or [
// folds what is indented under it, up to its closing line.
func (p *detailPane) buildTree(src string, w int, add func(string, int)) {
	lines := strings.Split(strings.TrimRight(src, "\n"), "\n")
	indent := func(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if p.filter != "" { // a filtered tree is the lines that match
			if p.match(l) {
				add(printedLine(ansi.Truncate(l, w, "…")), -1)
			}
			continue
		}
		t := strings.TrimRight(l, " ")
		opens := strings.HasSuffix(t, "{") || strings.HasSuffix(t, "[")
		if !opens {
			add(printedLine(ansi.Truncate(l, w, "…")), -1)
			continue
		}
		mark := "▾ "
		if p.folded[i] {
			mark = "▸ "
		}
		ind := indent(l)
		shown := strings.Repeat(" ", ind) + styleDim.Render(mark) + strings.TrimLeft(l, " ")
		if !p.folded[i] {
			add(printedLine(ansi.Truncate(shown, w, "…")), i)
			continue
		}
		j := i + 1 // to the closing line, at the same indent
		for j < len(lines) && indent(lines[j]) > ind {
			j++
		}
		closing := ""
		if j < len(lines) {
			closing = strings.TrimSpace(lines[j])
		}
		n := j - i - 1
		add(ansi.Truncate(shown+styleDim.Render(fmt.Sprintf(" … %d %s ", n, plural(n, "line", "lines")))+closing, w, "…"), i)
		i = j
	}
}

// closeGlyph closes the pane. ✕ (U+2715) is drawn two cells wide by some
// terminals' fonts, which pushes the box's corner onto the next row; ×
// is one cell.
const closeGlyph = "×"

// detailsView draws the pane w by h: over the screen with ‹ Back and the
// key help, or beside the chat in a box like the chat's.
func (m *model) detailsView(w, h int, overlay bool) []string {
	if overlay {
		return m.detailsBody(w, h, true)
	}
	inner := m.detailsBody(w-2, h-1, false)
	p := m.details
	border := styleBorder
	if m.paneFocus || m.drag == "details" {
		border = styleAccent
	}
	title := styleStrong.Render("Details")
	var crumbs [][2]string
	if p.scan != nil {
		crumbs = m.scanCrumbs(p)
		title = p.crumbLine(crumbs, 3, w-9, -1) // its hits come below, on the border
	}
	fill := max(w-ansi.StringWidth(title)-9, 0)
	out := []string{border.Render("╭─ ") + title + border.Render(" "+strings.Repeat("─", fill)+" ") + styleAccent.Render(closeGlyph) + border.Render(" ─╮")}
	for _, l := range inner[1:] {
		out = append(out, border.Render("│")+l+strings.Repeat(" ", max(w-2-ansi.StringWidth(l), 0))+border.Render("│"))
	}
	out = append(out, border.Render("╰"+strings.Repeat("─", max(w-2, 0))+"╯"))
	for i := range p.hits {
		if p.hits[i].act == "details-close" {
			p.hits[i].x0, p.hits[i].x1 = w-4, w-2
			continue
		}
		p.hits[i].x0++
		p.hits[i].x1++
	}
	if crumbs != nil { // on the border: the crumbs are the title
		p.hits = slices.DeleteFunc(p.hits, func(h hit) bool { return h.y <= 0 && h.act != "details-close" })
		p.crumbLine(crumbs, 3, w-9, 0)
	}
	return out
}

// detailsBody is the pane's content w by h; the first line is its title.
func (m *model) detailsBody(w, h int, overlay bool) []string {
	p := m.details
	p.overlay = overlay
	p.hits = nil
	a := m.agent
	e := a.entry(p.entry)
	var out []string
	act := func(line string, acts ...[2]string) string { // label, act
		x := ansi.StringWidth(line)
		for i, ac := range acts {
			if i > 0 {
				line += styleDim.Render(" · ")
				x += 3
			}
			if x+ansi.StringWidth(ac[0]) > w { // wrap
				out = append(out, line)
				line, x = " ", 1
			}
			p.hits = append(p.hits, hit{len(out), x, x + ansi.StringWidth(ac[0]), ac[1]})
			line += styleAccent.Render(ac[0])
			x += ansi.StringWidth(ac[0])
		}
		return line
	}
	// title
	if overlay {
		out = append(out, act("", [2]string{headerBack, "details-close"})+"  "+styleStrong.Render("Details"))
	} else {
		title := styleStrong.Render(" Details")
		pad := max(w-ansi.StringWidth(title)-2, 1)
		p.hits = append(p.hits, hit{0, w - 2, w, "details-close"})
		out = append(out, title+strings.Repeat(" ", pad)+styleAccent.Render(closeGlyph+" "))
	}
	if e == nil {
		out = append(out, styleDim.Render("This step is gone."))
		return fit(out, w, h)
	}
	pad := func(l string) string { return " " + l }
	p.build(m, w-2)    // first: the header says what the body is
	if p.scan != nil { // the title is where the user is: target › Findings › check
		p.hits = slices.DeleteFunc(p.hits, func(h hit) bool { return h.y == 0 && h.act != "details-close" })
		if overlay {
			back := styleAccent.Render(headerBack) // its tap is the title's, above
			out[0] = back + "  " + p.crumbLine(m.scanCrumbs(p), ansi.StringWidth(back)+2, w, 0)
		} else {
			title := " " + p.crumbLine(m.scanCrumbs(p), 1, w-3, 0)
			out[0] = title + strings.Repeat(" ", max(w-ansi.StringWidth(title)-2, 1)) + styleAccent.Render(closeGlyph+" ")
		}
	}
	// the step: its query, highlighted, or its line
	head := e.text
	if e.pol != nil {
		head = styleStrong.Render(e.pol.title()) + "  " + visible(filepath.Base(e.pol.file))
	}
	var q *queryInfo
	switch e.kind {
	case chatMQL:
		q = e.q
		head = highlightMQL(e.text)
	case chatTool:
		head = strings.Join(toolGroup(a.registry, a.entries, p.entry-a.base), ", ")
	}
	hl := strings.Split(ansi.Wrap(head, w-2, " "), "\n")
	if len(hl) > 3 {
		hl = append(hl[:3], "…")
	}
	for _, l := range hl {
		if p.scan != nil {
			break // the crumbs name it
		}
		out = append(out, pad(l))
	}
	// what it ran on, when, how long, how much
	if q != nil {
		meta := []string{q.target, q.took.Round(10 * time.Millisecond).String(), q.at.Format("15:04")}
		if cols, rows := tableOf(q); cols != nil {
			meta = append(meta, fmt.Sprintf("%d %s", len(rows), plural(len(rows), "row", "rows")))
		}
		if q.byAgent {
			meta = append(meta, "by the agent")
		}
		out = append(out, pad(styleDim.Render(ansi.Truncate(strings.Join(slices.DeleteFunc(meta, func(s string) bool { return s == "" }), " · "), w-2, "…"))))
		out = append(out, pad(ansi.Truncate(printedLine(q.summary), w-2, "…")))
		acts := [][2]string{{"Copy MQL", "details-copy"}, {"Export JSON", "details-json"}}
		if p.cols != nil || p.raw && isList(q) {
			acts = append(acts, [2]string{"Export CSV", "details-csv"})
		}
		acts = append(acts, [2]string{"Re-run", "details-rerun"}, [2]string{"Ask about this ›", "details-ask"})
		out = append(out, act(" ", acts...))
		// the view and the filter
		view := [][2]string{{"Table", "details-view"}, {"Raw", "details-raw"}}
		if p.cols == nil && !p.raw || p.raw && !isList(q) {
			view[0][0] = "Tree"
		}
		line := " "
		for i, v := range view {
			if i > 0 {
				line += styleDim.Render(" │ ")
			}
			if (i == 1) == p.raw {
				line += styleStrong.Render(v[0])
				continue
			}
			x := ansi.StringWidth(line)
			p.hits = append(p.hits, hit{len(out), x, x + len(v[0]), v[1]})
			line += styleAccent.Render(v[0])
		}
		switch {
		case p.editing:
			line += styleDim.Render("   / ") + p.filter + styleAccent.Render("▏")
		case p.filter != "":
			line += styleDim.Render("   filter: ") + p.filter
		}
		out = append(out, ansi.Truncate(line, w, "…"))
	} else if v := e.pol; v != nil {
		for _, l := range v.policyMeta() {
			out = append(out, pad(ansi.Truncate(l, w-2, "…")))
		}
		acts := [][2]string{{"Copy", "details-copy"}}
		if !v.saved && v.plan != nil && a.asking() == nil {
			acts = append([][2]string{{"Save…", "details-save"}}, acts...)
		}
		line := act(" ", append(acts, [2]string{"Ask about this ›", "details-ask"})...)
		switch {
		case p.editing:
			line += styleDim.Render("   / ") + p.filter + styleAccent.Render("▏")
		case p.filter != "":
			line += styleDim.Render("   filter: ") + p.filter
		}
		out = append(out, ansi.Truncate(line, w, "…"))
	} else if p.scan != nil {
		out = m.scanHeader(p, e, w, out)
	} else if e.summary != "" && e.kind != chatTool {
		out = append(out, pad(styleDim.Render(ansi.Truncate(e.summary, w-2, "…"))))
	}
	out = append(out, styleBorder.Render(strings.Repeat("─", w)))
	// the body, from the cursor's page
	room := max(h-len(out), 1)
	if overlay {
		room = max(room-1, 1) // the key help
	}
	p.bodyH = room
	p.cur = min(max(p.cur, 0), len(p.body)-1)
	if p.cur < p.top {
		p.top = p.cur
	}
	if p.cur >= p.top+room {
		p.top = p.cur - room + 1
	}
	p.top = min(max(p.top, 0), max(len(p.body)-room, 0))
	bodyY := len(out)
	for i := p.top; i < min(p.top+room, len(p.body)); i++ {
		l := p.body[i]
		lead := " "
		if i == p.cur && m.paneFocus {
			lead = styleAccent.Render("▌")
		}
		out = append(out, lead+l)
		if sp := p.scan; sp != nil && sp.check >= 0 && i == sp.copyRow { // Copy on the MQL block, before its line
			p.hits = append([]hit{{len(out) - 1, 1 + sp.copyX, 1 + sp.copyX + 4, "scan-copy"}}, p.hits...)
		}
		p.hits = append(p.hits, hit{len(out) - 1, 0, w, fmt.Sprintf("details-line:%d", i)})
	}
	if below := len(p.body) - p.top - room; below > 0 && len(out) > bodyY {
		last := ansi.Truncate(out[len(out)-1], w-12, "")
		out[len(out)-1] = last + strings.Repeat(" ", max(w-12-ansi.StringWidth(last), 0)) + styleDim.Render(fmt.Sprintf("↓ %d more", below))
	}
	if p.scan != nil && p.scan.menu != "" {
		out = p.menuOver(out, w)
	}
	out = fit(out, w, h-boolInt(overlay))
	if overlay {
		out = append(out, m.detailsHelp(w))
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// isList tells whether a query returned a list.
func isList(q *queryInfo) bool {
	return q != nil && strings.HasPrefix(strings.TrimSpace(q.json), "[")
}

// detailsHelp is the pane's key help.
func (m *model) detailsHelp(w int) string {
	p := m.details
	if m.agent.asking() != nil { // over the question it is about
		return helpLine([]keyHelp{{"esc", "back to the question", 10}, {"↑↓", "scroll", 9}, {"pgup/pgdn", "page", 8}}, w, small(w, m.height))
	}
	if p.editing {
		return helpLine([]keyHelp{{"enter", "keep filter", 10}, {"esc", "clear", 9}}, w, small(w, m.height))
	}
	if sp := p.scan; sp != nil {
		var keys []keyHelp
		switch {
		case sp.menu == "export":
			keys = []keyHelp{{"↑↓", "move", 8}, {"enter", "export", 10}, {"esc", "close", 9}}
		case sp.menu != "":
			keys = []keyHelp{{"↑↓", "move", 8}, {"space", "on/off", 10}, {"esc", "close", 9}}
		case sp.chips:
			keys = []keyHelp{{"←→", "move", 10}, {"space", "open", 9}, {"↓", "list", 8}}
		case sp.check >= 0:
			keys = []keyHelp{{"esc", "back", 10}, {"↑↓", "scroll", 8}, {"c", "copy", 6}, {"a", "ask", 7}}
		default:
			esc := keyHelp{"esc", "close", 10}
			if p.filter != "" {
				esc.desc = "clear filter"
			}
			keys = []keyHelp{esc, {"↑↓", "move", 9}, {"enter", "open", 9}, {"t", "filters", 6},
				{"/", "filter", 7}, {"g", "by policy", 5}, {"e", "export", 4}}
			if s := m.scanByID(sp.id); s != nil && s.conn.Name != "" {
				keys = append(keys, keyHelp{"r", "scan again", 4})
			}
			keys = append(keys, keyHelp{"a", "ask", 8})
		}
		if m.paneSplit() {
			keys = append(keys, keyHelp{"tab", "chat", 6})
		}
		return helpLine(keys, w, small(w, m.height))
	}
	if e := m.agent.entry(p.entry); e != nil && e.pol != nil {
		keys := []keyHelp{{"esc", "close", 10}, {"↑↓", "scroll", 9}, {"/", "filter", 8}, {"c", "copy", 6}, {"a", "ask", 5}}
		if !e.pol.saved {
			keys = append(keys, keyHelp{"s", "save", 7})
		}
		if m.paneSplit() {
			keys = append(keys, keyHelp{"tab", "chat", 6})
		}
		return helpLine(keys, w, small(w, m.height))
	}
	keys := []keyHelp{{"esc", "close", 10}, {"↑↓", "move", 9}, {"/", "filter", 8}, {"v", "raw", 6}}
	if p.cols != nil {
		keys = append(keys, keyHelp{"s", "sort", 6})
	}
	if p.node != nil && slices.ContainsFunc(p.node, func(n int) bool { return n >= 0 }) {
		keys = append(keys, keyHelp{"enter", "fold", 7})
	}
	keys = append(keys, keyHelp{"c", "copy MQL", 5}, keyHelp{"r", "re-run", 4}, keyHelp{"a", "ask", 5}, keyHelp{"alt+↑↓", "step", 3})
	if m.paneSplit() {
		keys = append(keys, keyHelp{"tab", "chat", 6})
	}
	return helpLine(keys, w, small(w, m.height))
}

// detailsKey handles a key while the pane has the focus; it reports
// whether it used it.
func (m *model) detailsKey(k tea.KeyMsg) (tea.Cmd, bool) {
	p := m.details
	s := k.String()
	if p.editing {
		switch s {
		case "enter":
			p.editing = false
		case "esc":
			p.editing, p.filter = false, ""
		case "backspace":
			if r := []rune(p.filter); len(r) > 0 {
				p.filter = string(r[:len(r)-1])
			}
		case "ctrl+c":
			return nil, false
		default:
			if k.Type == tea.KeyRunes || k.Type == tea.KeySpace {
				p.filter += string(k.Runes)
			}
		}
		p.cur, p.top = 0, 0
		return nil, true
	}
	if p.scan != nil {
		// the rows the keys mean: keys can come faster than frames, and
		// before the first
		w := p.builtW
		if w == 0 {
			w, _ = m.frameSize()
			if m.paneSplit() {
				_, w = m.splitWidths(w)
			}
			w -= 2
		}
		p.build(m, w)
		if used, act := m.scanPaneKey(p, s); used {
			p.cur = min(max(p.cur, 0), max(len(p.body)-1, 0))
			if act != nil {
				return m.detailsAct(act[0]), true
			}
			return nil, true
		}
	}
	page := max(p.bodyH-1, 1)
	p.moved = true
	if p.pol != nil {
		switch s {
		case "s":
			return m.detailsAct("details-save"), true
		case "v", "r":
			return nil, true
		}
	}
	switch s {
	case "esc":
		if p.filter != "" {
			p.filter = ""
			return nil, true
		}
		m.closeDetails()
	case "up", "k":
		p.cur--
	case "down", "j":
		p.cur++
	case "pgup":
		p.cur -= page
	case "pgdown", " ":
		p.cur += page
	case "home", "g":
		p.cur = 0
	case "end", "G":
		p.cur = len(p.body) - 1
	case "enter":
		p.fold()
	case "/":
		p.editing = true
	case "v":
		p.raw = !p.raw
		p.cur, p.top = 0, 0
	case "s":
		p.nextSort()
	case "c":
		return m.detailsAct("details-copy"), true
	case "r":
		return m.detailsAct("details-rerun"), true
	case "a":
		return m.detailsAct("details-ask"), true
	case "alt+up":
		m.moveStep(-1)
		m.focusPane(true)
	case "alt+down":
		m.moveStep(1)
		m.focusPane(true)
	case "tab", "shift+tab":
		if m.paneSplit() {
			m.focusPane(false)
		}
	default:
		if p.scan != nil && (k.Type == tea.KeyRunes || k.Type == tea.KeySpace) {
			return nil, true // a letter the results do not use types nowhere
		}
		return nil, false
	}
	p.cur = min(max(p.cur, 0), max(len(p.body)-1, 0))
	return nil, true
}

// fold folds or unfolds the tree node at the cursor.
func (p *detailPane) fold() {
	if p.cur < 0 || p.cur >= len(p.node) || p.node[p.cur] < 0 {
		return
	}
	if p.folded == nil {
		p.folded = map[int]bool{}
	}
	n := p.node[p.cur]
	if p.folded[n] {
		delete(p.folded, n)
	} else {
		p.folded[n] = true
	}
	p.built = ""
}

// nextSort sorts by the next column: up, then down, then the next one.
func (p *detailPane) nextSort() {
	if p.cols == nil {
		return
	}
	switch {
	case p.sortCol < 0:
		p.sortCol, p.desc = 0, false
	case !p.desc:
		p.desc = true
	case p.sortCol+1 < len(p.cols):
		p.sortCol, p.desc = p.sortCol+1, false
	default:
		p.sortCol, p.desc = -1, false
	}
}

// detailsMouse handles a tap or the wheel on the pane at x, y of the
// screen.
func (m *model) detailsMouse(msg tea.MouseMsg) tea.Cmd {
	p := m.details
	if step := wheel(msg); step != 0 {
		p.moved = true
		p.cur = min(max(p.cur-3*step, 0), max(len(p.body)-1, 0))
		return nil
	}
	if !isClick(msg) {
		return nil
	}
	m.paneFocus, m.dockFocus = true, false
	h, ok := hitAt(p.hits, msg.X-p.x0, msg.Y-p.y0)
	if sp := p.scan; sp != nil && sp.menu != "" && (!ok || !strings.HasPrefix(h.act, "scan-pick:") && !strings.HasPrefix(h.act, "scan-menu:")) {
		sp.menu = "" // a tap outside the dropdown closes it
		return nil
	}
	if !ok {
		return nil
	}
	if act, n := h.arg(); act == "details-line" {
		if p.scan != nil {
			p.scan.chips = false
			if p.cur == n && p.scan.check < 0 {
				p.cur = n
				m.scanPaneKey(p, "enter") // a second tap opens the check
				return nil
			}
		} else if p.cur == n {
			p.fold()
		}
		p.cur = n
		return nil
	}
	return m.detailsAct(h.act)
}

// detailsAct does what a pane's button says.
func (m *model) detailsAct(act string) tea.Cmd {
	p := m.details
	if p == nil {
		return nil
	}
	a := m.agent
	e := a.entry(p.entry)
	var q *queryInfo
	if e != nil {
		q = e.q
	}
	if p.scan != nil && strings.HasPrefix(act, "scan-") {
		return m.scanAct(p, e, act)
	}
	switch act {
	case "details-close":
		m.closeDetails()
	case "details-view":
		p.raw = false
	case "details-raw":
		p.raw = true
	case "details-copy":
		if e == nil || e.kind != chatMQL && e.pol == nil {
			return nil
		}
		copyText := m.copyText
		if copyText == nil {
			copyText = func(s string) { termenv.DefaultOutput().Copy(s) }
		}
		if e.pol != nil {
			copyText(e.pol.text)
			return m.flashNote("copied the policy")
		}
		copyText(e.text)
		return m.flashNote("copied the MQL")
	case "details-save":
		if e == nil || e.pol == nil || e.pol.saved {
			return nil
		}
		return m.reviewDrafts("")
	case "details-json", "details-csv":
		if q == nil {
			return nil
		}
		format := strings.TrimPrefix(act, "details-")
		data, err := exportQuery(q, format)
		if err != nil {
			m.note(err.Error())
			return nil
		}
		m.confirm("Write this result to a "+strings.ToUpper(format)+" file in the current directory?", "Write",
			func() tea.Msg {
				name, err := writeNew("cnspec-query-"+now().Format("20060102-150405")+"."+format, data)
				return exportDoneMsg{name, err}
			})
	case "details-rerun":
		if e == nil || e.kind != chatMQL {
			return nil
		}
		n := a.base + len(a.entries)
		cmd := m.query(pendingQuery{src: e.text, byAgent: e.byAgent})
		if a.entry(n) != nil {
			m.openDetails(n) // the pane follows the new run
		}
		return cmd
	case "details-ask":
		if e == nil {
			return nil
		}
		about := e.text
		if q != nil {
			about = fmt.Sprintf("`%s` (%s)", e.text, q.summary)
		}
		if e.pol != nil {
			about = "the policy " + filepath.Base(e.pol.file)
		}
		a.mql = false
		a.setInput([]rune("About "+about+": "), len([]rune("About "+about+": ")))
		if !m.paneSplit() {
			m.details = nil
		}
		m.paneFocus, m.dockFocus = false, true
	}
	return nil
}

// exportQuery is a result as JSON, indented, or as CSV when it is a table.
func exportQuery(q *queryInfo, format string) ([]byte, error) {
	if format == "csv" {
		cols, rows := tableOf(q)
		if cols == nil {
			return nil, fmt.Errorf("only a list of rows exports as CSV; export JSON instead")
		}
		var b bytes.Buffer
		w := csv.NewWriter(&b)
		_ = w.Write(csvcell.EscapeRow(cols))
		for _, row := range rows {
			_ = w.Write(csvcell.EscapeRow(row))
		}
		w.Flush()
		return b.Bytes(), w.Error()
	}
	var b bytes.Buffer
	if err := json.Indent(&b, []byte(q.json), "", "  "); err != nil {
		return nil, fmt.Errorf("the result was cut, so it is not whole JSON: %w", err)
	}
	b.WriteByte('\n')
	return b.Bytes(), nil
}

// writeNew writes data to a new file readable only by this user; it never
// overwrites a file or follows a link put in its place.
func writeNew(name string, data []byte) (string, error) {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return "", err
	}
	return name, f.Close()
}

// stepKey handles the keys that select steps and open the pane; it
// reports whether it used the key.
func (m *model) stepKey(k tea.KeyMsg) (tea.Cmd, bool) {
	if m.paneKeys() {
		m.focusPane(true) // over the screen, the pane has every key
		return m.detailsKey(k)
	}
	a := m.agent
	if !m.dockFocus || !m.dockShown() || a.asking() != nil || m.menuOpen() || m.suggestOpen() {
		return nil, false
	}
	switch s := k.String(); {
	case s == "alt+up":
		m.moveStep(-1)
		return nil, true
	case s == "alt+down":
		m.moveStep(1)
		return nil, true
	case (s == "tab" || s == "shift+tab") && m.details != nil && m.paneSplit():
		m.focusPane(true) // what is typed waits in the input
		return nil, true
	case a.input != "":
		return nil, false
	case s == "esc" && m.details != nil:
		m.closeDetails() // with nothing typed, esc closes the pane beside the chat
		return nil, true
	case s == "enter" && a.selected() >= 0:
		m.openDetails(a.selected())
		return nil, true
	case s == "esc" && a.selected() >= 0 && m.details == nil && !a.busy:
		a.selectStep(-1)
		return nil, true
	}
	return nil, false
}
