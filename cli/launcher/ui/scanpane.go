// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/internal/csvcell"
	"go.mondoo.com/cnspec/reports/reportdoc"
)

// The details pane on a scan: the same pane as a query's, its content the
// scan's checks in one list, failed first and by severity. Tags above the
// list filter it (policies, states, severities; / by text), enter opens a
// check in the pane, ‹ Back returns to the list, and g groups the list by
// policy.

// scanPane is the pane's state on a scan.
type scanPane struct {
	id             int               // the session's scan
	checks         []agent.CheckData // all of them, worst first
	assets         int
	tags           []scanTag
	on             map[string]bool // the tags turned on, by key
	chip           int             // the control the keys are on, while chips is set
	chips          bool            // the controls (policy tags, dropdowns) have the keys
	menu           string          // the dropdown open: "state", "sev", "export" or ""
	sel            int             // the dropdown's item the keys are on
	copyRow, copyX int             // the body line and column of Copy on an open check's MQL, -1 for none
	group          bool            // the list grouped by policy
	check          int             // the check open in the pane, -1 for the list
	back           int             // the list's cursor, to return to
	rows           []int           // per body line: its check, -1 for none
}

// scanTag is a filter tag above the list.
type scanTag struct {
	key, label string
	count      int
}

// tag groups: a check passes when, in each group with a tag on, one of
// them matches it.
const (
	tagPolicy = "policy:"
	tagState  = "state:"
	tagSev    = "sev:"
)

var scanStates = []struct {
	key, label string
	outcome    reportdoc.Outcome
}{
	{"failed", "Failed", reportdoc.OutcomeFail}, {"errored", "Errored", reportdoc.OutcomeError},
	{"passed", "Passed", reportdoc.OutcomePass}, {"skipped", "Skipped", reportdoc.OutcomeSkipped},
}

var scanSevs = []string{"critical", "high", "medium", "low"}

// newScanPane reads scan s; the list shows failed and errored checks.
func newScanPane(s *sessionScan) *scanPane {
	sp := &scanPane{id: s.ID, check: -1, on: map[string]bool{tagState + "failed": true, tagState + "errored": true}}
	assets := agent.Assets(s.Report)
	sp.assets = len(assets)
	for _, a := range assets {
		sp.checks = append(sp.checks, a.Checks...)
	}
	slices.SortStableFunc(sp.checks, agent.WorstFirst)
	pols := map[string]int{}
	for _, c := range sp.checks {
		for _, p := range c.Policies {
			pols[p]++
		}
	}
	for _, p := range slices.Sorted(func(yield func(string) bool) {
		for k := range pols {
			if !yield(k) {
				return
			}
		}
	}) {
		sp.tags = append(sp.tags, scanTag{tagPolicy + p, policyShort(p), pols[p]})
	}
	for _, st := range scanStates {
		n := 0
		for _, c := range sp.checks {
			if c.Outcome == st.outcome {
				n++
			}
		}
		sp.tags = append(sp.tags, scanTag{tagState + st.key, st.label, n})
	}
	for _, sev := range scanSevs {
		n := 0
		for _, c := range sp.checks {
			if c.Outcome == reportdoc.OutcomeFail && c.SeverityName() == sev {
				n++
			}
		}
		sp.tags = append(sp.tags, scanTag{tagSev + sev, strings.ToUpper(sev[:1]) + sev[1:], n})
	}
	return sp
}

// policyShort is a policy's title for a list column or a tag.
func policyShort(title string) string { return strings.TrimPrefix(title, "Mondoo ") }

// passes tells whether check c passes the tags and the text filter.
func (sp *scanPane) passes(c agent.CheckData, filter string) bool {
	group := func(prefix string, match func(string) bool) bool {
		any := false
		for k, on := range sp.on {
			if on && strings.HasPrefix(k, prefix) {
				any = true
				if match(strings.TrimPrefix(k, prefix)) {
					return true
				}
			}
		}
		return !any
	}
	if !group(tagPolicy, func(p string) bool { return slices.Contains(c.Policies, p) }) {
		return false
	}
	if !group(tagState, func(s string) bool {
		i := slices.IndexFunc(scanStates, func(x struct {
			key, label string
			outcome    reportdoc.Outcome
		}) bool {
			return x.key == s
		})
		return i >= 0 && scanStates[i].outcome == c.Outcome
	}) {
		return false
	}
	if !group(tagSev, func(s string) bool { return c.Outcome == reportdoc.OutcomeFail && c.SeverityName() == s }) {
		return false
	}
	if filter == "" {
		return true
	}
	return matchFold(c.Title()+" "+strings.Join(c.Policies, " ")+" "+c.SeverityName()+" "+c.Asset, filter)
}

func matchFold(s, sub string) bool { return strings.Contains(strings.ToLower(s), strings.ToLower(sub)) }

// shown are the checks that pass, by index.
func (sp *scanPane) shown(filter string) []int {
	var out []int
	for i, c := range sp.checks {
		if sp.passes(c, filter) {
			out = append(out, i)
		}
	}
	return out
}

// buildScan makes the body: the list, or the open check.
func (p *detailPane) buildScan(w int, add func(string, int)) {
	sp := p.scan
	sp.rows = nil
	line := func(l string, check int) {
		add(l, -1)
		sp.rows = append(sp.rows, check)
	}
	if sp.check >= 0 {
		lines, at := checkLines(sp.checks[sp.check], w)
		sp.copyRow, sp.copyX = -1, 0
		if at[0] >= 0 {
			sp.copyRow, sp.copyX = len(sp.rows)+at[0], at[1]
		}
		for _, l := range lines {
			line(l, -1)
		}
		return
	}
	shown := sp.shown(p.filter)
	if len(shown) == 0 {
		line(styleDim.Render("No check matches the tags."), -1)
		return
	}
	row := func(i int) string {
		c := sp.checks[i]
		pol := ""
		if len(c.Policies) > 0 && !sp.group {
			pol = policyShort(c.Policies[0])
		}
		polW := min(ansi.StringWidth(pol), max(w/4, 10))
		pre := outcomeStyleOf(c.Outcome).Render(checkIcon(c.Outcome)) + " "
		sev := strings.Repeat(" ", severityWidth)
		if c.Outcome == reportdoc.OutcomeFail {
			label := strings.ToUpper(c.SeverityName())
			sev = sevStyle(label).Render(fmt.Sprintf("%-*s", severityWidth, label))
		}
		titleW := max(w-2-severityWidth-1-polW-2, 8)
		if polW == 0 {
			titleW = max(w-2-severityWidth-1, 8)
		}
		title := ansi.Truncate(c.Title(), titleW, "…")
		l := pre + sev + " " + title
		if polW > 0 {
			l += strings.Repeat(" ", max(titleW-ansi.StringWidth(title), 0)+2) + styleDim.Render(ansi.Truncate(pol, polW, "…"))
		}
		if sp.assets > 1 {
			l = ansi.Truncate(l, w-ansi.StringWidth(c.Asset)-3, "…") + styleDim.Render(" · "+c.Asset)
		}
		return l
	}
	if !sp.group {
		for _, i := range shown {
			line(row(i), i)
		}
		return
	}
	for _, t := range sp.tags {
		pol, ok := strings.CutPrefix(t.key, tagPolicy)
		if !ok {
			continue
		}
		var in []int
		for _, i := range shown {
			if slices.Contains(sp.checks[i].Policies, pol) {
				in = append(in, i)
			}
		}
		if len(in) == 0 {
			continue
		}
		line(styleSection.Render(fmt.Sprintf("%s (%d)", strings.ToUpper(pol), len(in))), -1)
		for _, i := range in {
			line(row(i), i)
		}
	}
}

// checkIcon is an outcome's mark in the list; every one a cell wide.
func checkIcon(o reportdoc.Outcome) string {
	switch o {
	case reportdoc.OutcomeFail:
		return "✗"
	case reportdoc.OutcomeError:
		return "!"
	case reportdoc.OutcomePass:
		return "✓"
	case reportdoc.OutcomeSkipped:
		return "–"
	}
	return "·"
}

// checkLines are a check in full, w wide: its title and where it ran, its
// MQL as a code block with Copy on it, what it found, then the policy's
// description, audit and remediation. copyAt is Copy's line and column.
func checkLines(c agent.CheckData, w int) (out []string, copyAt [2]int) {
	f := c.Finding()
	copyAt = [2]int{-1, -1}
	wrap := func(s string, st func(...string) string) {
		for _, l := range strings.Split(strings.TrimRight(clean(s), "\n"), "\n") {
			for _, wl := range strings.Split(ansi.Wrap(l, w, " "), "\n") {
				out = append(out, st(wl))
			}
		}
	}
	plain := func(s ...string) string { return strings.Join(s, "") }
	section := func(name, text string, st func(...string) string) {
		if strings.TrimSpace(text) == "" {
			return
		}
		out = append(out, "", styleSection.Render(name))
		wrap(strings.TrimSpace(text), st)
	}
	// the policy's texts are markdown; what the scan found is data
	prose := func(name, text string) {
		if strings.TrimSpace(text) == "" {
			return
		}
		out = append(out, "", styleSection.Render(name))
		out = append(out, strings.Split(strings.TrimRight(renderMarkdown(clean(strings.TrimSpace(text)), w), "\n"), "\n")...)
	}
	wrap(f.Title, styleStrong.Render)
	meta := []string{outcomeStyleOf(c.Outcome).Render(checkIcon(c.Outcome) + " " + c.Outcome.Label())}
	if c.Outcome == reportdoc.OutcomeFail {
		label := strings.ToUpper(c.SeverityName())
		meta = append(meta, sevStyle(label).Render(label))
	}
	meta = append(meta, styleDim.Render(c.Asset))
	for _, p := range c.Policies {
		meta = append(meta, styleDim.Render(policyShort(p)))
	}
	// styled already: wrapped as is, not cleaned (clean drops the escapes' ESC)
	out = append(out, strings.Split(ansi.Wrap(strings.Join(meta, styleDim.Render(" · ")), w, " "), "\n")...)
	if mql := strings.TrimSpace(f.MQL); mql != "" {
		out = append(out, "")
		head, at := codeHead("MQL", "Copy", w)
		copyAt = [2]int{len(out), at}
		out = append(out, head)
		out = append(out, mqlBlock(mql, w)...)
	}
	result := f.Result
	if result == "" {
		result = f.Error
	}
	section("RESULT", result, plain)
	prose("DESCRIPTION", f.Description)
	prose("AUDIT", f.Audit)
	prose("REMEDIATION", f.Remediation)
	return out, copyAt
}

// codeHead is a code block's first line, w wide: its label on the left, a
// control on the right; at is the control's column.
func codeHead(label, control string, w int) (string, int) {
	bg := styleCodeBlock.GetBackground()
	gap := max(w-2-ansi.StringWidth(label)-ansi.StringWidth(control), 1)
	at := 1 + ansi.StringWidth(label) + gap
	return styleCodeBlock.Padding(0).Render(" ") +
		styleDim.Background(bg).Render(label+strings.Repeat(" ", gap)) +
		styleAccent.Background(bg).Bold(true).Render(control) +
		styleCodeBlock.Padding(0).Render(" "), at
}

// mqlBlock is MQL as a code block, w wide: highlighted on the block's
// shade, lines that do not fit wrapped.
func mqlBlock(src string, w int) []string {
	bg := styleCodeBlock.GetBackground()
	base := styleCodeBlock.Padding(0)
	inner := max(w-2, 4)
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(src, "\t", "    "), "\n") {
		for _, wl := range strings.Split(ansi.Hardwrap(l, inner, true), "\n") {
			styles := mqlStyles(wl)
			var b strings.Builder
			b.WriteString(base.Render(" "))
			for i, r := range []rune(wl) {
				st := base
				if i < len(styles) && styles[i] != nil {
					st = styles[i].Background(bg)
				}
				b.WriteString(st.Render(string(r)))
			}
			b.WriteString(base.Render(strings.Repeat(" ", max(inner-ansi.StringWidth(wl), 0)+1)))
			out = append(out, b.String())
		}
	}
	return out
}

// scanHeader is the pane's head on a scan: in the list, cnspec's summary
// and the filter row (Policy ▾ · State ▾ · Severity ▾, Export ▾ on the
// right); on an open check nothing, the crumbs say where it is.
func (m *model) scanHeader(p *detailPane, e *chatEntry, w int, out []string) []string {
	sp := p.scan
	if sp.check >= 0 {
		return out
	}
	if e.scan != nil {
		for _, l := range strings.Split(ansi.Wrap(strings.TrimSuffix(e.scan.prose, detailsPointer), w-2, " "), "\n") {
			out = append(out, " "+l)
		}
	}
	ctl := sp.controls()
	render := func(i int) string {
		act := ctl[i]
		name := strings.TrimPrefix(act, "scan-menu:")
		label := "Export ▾"
		if g := menuGroups[name]; g != "" {
			label = sp.menuLabel(g)
		}
		st := styleButton
		if name == sp.menu {
			st = stylePrimary
		}
		if sp.chips && sp.chip == i && m.paneFocus {
			st = st.Underline(true)
		}
		return st.Render(ansi.Truncate(label, max(w-4, 8), "…"))
	}
	line, x := " ", 1
	for i := range ctl[:len(ctl)-1] { // the filters, wrapping
		it := render(i)
		iw := ansi.StringWidth(it)
		if x > 1 && x+2+iw > w {
			out = append(out, line)
			line, x = " ", 1
		}
		if x > 1 {
			line += "  "
			x += 2
		}
		p.hits = append(p.hits, hit{len(out), x, x + iw, ctl[i]})
		line += it
		x += iw
	}
	// Export ▾ on the right of the last row, or under it
	exp := render(len(ctl) - 1)
	ew := ansi.StringWidth(exp)
	if x+2+ew > w-1 {
		out = append(out, line)
		line, x = " ", 1
	}
	at := max(w-1-ew, x)
	line += strings.Repeat(" ", at-x) + exp
	p.hits = append(p.hits, hit{len(out), at, at + ew, ctl[len(ctl)-1]})
	out = append(out, line)
	switch {
	case p.editing:
		out = append(out, styleDim.Render(" / ")+p.filter+styleAccent.Render("▏"))
	case p.filter != "":
		out = append(out, styleDim.Render(" filter: ")+p.filter)
	}
	return out
}

// scanCrumbs are the pane's title on a scan: the target, Findings, and the
// check open; each but the last a tap up to it.
func (m *model) scanCrumbs(p *detailPane) [][2]string {
	sp := p.scan
	target := "Scan"
	if s := m.scanByID(sp.id); s != nil && s.Target != "" {
		target = s.Target
	}
	out := [][2]string{{target, "scan-crumb:0"}, {"Findings", "scan-crumb:1"}}
	if sp.check >= 0 {
		out = append(out, [2]string{sp.checks[sp.check].Title(), ""})
	}
	return out
}

// crumbLine draws crumbs from cell x on, at most w cells wide: the last
// strong, the others links; it adds their hits on line y.
func (p *detailPane) crumbLine(crumbs [][2]string, x, w, y int) string {
	var b strings.Builder
	for i, c := range crumbs {
		if i > 0 {
			b.WriteString(styleDim.Render(" › "))
			x += 3
		}
		label := c[0]
		if i == len(crumbs)-1 {
			label = ansi.Truncate(label, max(w-x, 4), "…")
			b.WriteString(styleStrong.Render(label))
			break
		}
		lw := ansi.StringWidth(label)
		p.hits = append(p.hits, hit{y, x, x + lw, c[1]})
		b.WriteString(styleAccent.Render(label))
		x += lw
	}
	return b.String()
}

// toggleTag turns tag i on or off.
// controls are what the keys move over above the list: the Policy, State
// and Severity dropdowns, then Export ▾.
func (sp *scanPane) controls() []string {
	return []string{"scan-menu:policy", "scan-menu:state", "scan-menu:sev", "scan-menu:export"}
}

// menuGroups are the dropdowns that filter, by the tag group they set.
var menuGroups = map[string]string{"policy": tagPolicy, "state": tagState, "sev": tagSev}

// menuItem is a line of a dropdown and what picking it does.
type menuItem struct{ label, act string }

// menuItems are the open dropdown's lines: the states or severities with
// their counts, a mark on those turned on; or the export formats.
func (sp *scanPane) menuItems() []menuItem {
	if sp.menu == "export" {
		return []menuItem{{"JSON", "scan-json"}, {"CSV", "scan-csv"}}
	}
	group := menuGroups[sp.menu]
	if group == "" {
		return nil
	}
	lw := 0
	for _, t := range sp.tags {
		if strings.HasPrefix(t.key, group) {
			lw = max(lw, ansi.StringWidth(t.label))
		}
	}
	var out []menuItem
	for i, t := range sp.tags {
		if strings.HasPrefix(t.key, group) {
			mark := "[ ] "
			if sp.on[t.key] {
				mark = "[x] "
			}
			label := t.label + strings.Repeat(" ", lw-ansi.StringWidth(t.label))
			out = append(out, menuItem{fmt.Sprintf("%s%s %3d", mark, label, t.count), fmt.Sprintf("scan-tag:%d", i)})
		}
	}
	return out
}

// menuLabel is a dropdown's button: what it filters by and its choice,
// e.g. "State: Failed, Errored ▾"; "All" when nothing narrows it.
func (sp *scanPane) menuLabel(group string) string {
	name := map[string]string{tagPolicy: "Policy", tagState: "State", tagSev: "Severity"}[group]
	var on []string
	n := 0
	for _, t := range sp.tags {
		if strings.HasPrefix(t.key, group) {
			n++
			if sp.on[t.key] {
				on = append(on, t.label)
			}
		}
	}
	switch {
	case len(on) == 0 || len(on) == n:
		on = []string{"All"}
	case len(on) > 2:
		on = []string{fmt.Sprintf("%d of %d", len(on), n)}
	}
	return name + ": " + strings.Join(on, ", ") + " ▾"
}

// openMenu opens a dropdown, or closes it when it is the one open.
func (sp *scanPane) openMenu(name string) {
	if sp.menu == name {
		sp.menu = ""
		return
	}
	sp.menu, sp.sel = name, 0
}

func (sp *scanPane) toggleTag(i int) {
	if i < 0 || i >= len(sp.tags) {
		return
	}
	k := sp.tags[i].key
	sp.on[k] = !sp.on[k]
}

// scanKey handles a key of the pane on a scan, before the pane's own; it
// reports whether it used it.
func (m *model) scanPaneKey(p *detailPane, s string) (bool, *[2]string) {
	sp := p.scan
	if sp.menu != "" { // a dropdown has every key
		items := sp.menuItems()
		switch s {
		case "up", "k":
			sp.sel = max(sp.sel-1, 0)
		case "down", "j":
			sp.sel = min(sp.sel+1, len(items)-1)
		case " ", "enter", "x":
			return true, &[2]string{fmt.Sprintf("scan-pick:%d", sp.sel)}
		case "esc", "backspace", "left", "h", "tab", "shift+tab":
			sp.menu = ""
		case "ctrl+c":
			return false, nil
		}
		return true, nil
	}
	if sp.chips {
		ctl := sp.controls()
		switch s {
		case "left", "h", "shift+tab":
			sp.chip = max(sp.chip-1, 0)
		case "right", "l":
			sp.chip = min(sp.chip+1, len(ctl)-1)
		case " ", "enter", "x":
			sp.openMenu(strings.TrimPrefix(ctl[min(sp.chip, len(ctl)-1)], "scan-menu:"))
		case "down", "j", "esc":
			sp.chips = false
		default:
			return false, nil
		}
		return true, nil
	}
	if sp.check >= 0 {
		switch s {
		case "esc", "backspace", "left", "h":
			sp.check, p.cur = -1, sp.back
			return true, nil
		case "c":
			return true, &[2]string{"scan-copy"}
		case "a":
			return true, &[2]string{"scan-ask"}
		}
		return false, nil
	}
	switch s {
	case "up", "k":
		if p.cur == 0 {
			sp.chips = true // above the list: the tags
			return true, nil
		}
	case "enter":
		if p.cur >= 0 && p.cur < len(sp.rows) && sp.rows[p.cur] >= 0 {
			sp.back, sp.check, p.cur, p.top = p.cur, sp.rows[p.cur], 0, 0
		}
		return true, nil
	case "g":
		sp.group = !sp.group
		p.cur, p.top = 0, 0
		return true, nil
	case "t":
		sp.chips = true // the tags
		return true, nil
	case "e":
		sp.openMenu("export")
		return true, nil
	case "backspace":
		return true, &[2]string{"scan-crumb:0"} // up a level: the chat
	case "a":
		return true, &[2]string{"scan-ask"}
	case "r":
		return true, &[2]string{"scan-again"}
	case "v", "s", "c":
		return true, nil // the query's keys mean nothing here
	}
	return false, nil
}

// selectedCheck is the check the pane on a scan has open or under its
// cursor, or nil.
func (p *detailPane) selectedCheck() *agent.CheckData {
	sp := p.scan
	switch {
	case sp == nil:
		return nil
	case sp.check >= 0:
		return &sp.checks[sp.check]
	case p.cur >= 0 && p.cur < len(sp.rows) && sp.rows[p.cur] >= 0:
		return &sp.checks[sp.rows[p.cur]]
	}
	return nil
}

// checksCSV is the list as shown, as CSV.
func (sp *scanPane) checksCSV(filter string) ([]byte, error) {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	_ = w.Write([]string{"state", "severity", "title", "policies", "asset", "mrn"})
	for _, i := range sp.shown(filter) {
		c := sp.checks[i]
		sev := ""
		if c.Outcome == reportdoc.OutcomeFail {
			sev = c.SeverityName()
		}
		row := []string{c.Status(), sev, c.Title(), strings.Join(c.Policies, "; "), c.Asset, c.MRN()}
		for i := range row {
			row[i] = clean(row[i])
		}
		_ = w.Write(csvcell.EscapeRow(row))
	}
	w.Flush()
	return b.Bytes(), w.Error()
}

// scanAct does what a button or a tag of the pane on a scan says.
func (m *model) scanAct(p *detailPane, e *chatEntry, act string) tea.Cmd {
	sp := p.scan
	name, n := hit{act: act}.arg()
	s := m.scanByID(sp.id)
	switch name {
	case "scan-tag":
		sp.toggleTag(n)
		if i := slices.Index(sp.controls(), act); i >= 0 && sp.menu == "" {
			sp.chip, sp.chips = i, true // a policy tag: the keys stay on it
		}
		p.cur, p.top = 0, 0
	case "scan-menu":
		which := strings.TrimPrefix(act, "scan-menu:")
		sp.openMenu(which)
		if i := slices.Index(sp.controls(), act); i >= 0 {
			sp.chip, sp.chips = i, true
		}
	case "scan-pick":
		items := sp.menuItems()
		if n < 0 || n >= len(items) {
			return nil
		}
		sp.sel = n
		if sp.menu == "export" {
			sp.menu = "" // a format is one pick
		}
		return m.scanAct(p, e, items[n].act)
	case "scan-crumb":
		if n == 0 {
			m.closeDetails() // up to the chat
			return nil
		}
		sp.check, sp.menu, p.cur = -1, "", sp.back
	case "scan-copy":
		c := p.selectedCheck()
		if c == nil {
			return nil
		}
		copyText := m.copyText
		if copyText == nil {
			copyText = func(s string) { termenv.DefaultOutput().Copy(s) }
		}
		copyText(strings.TrimSpace(reportdoc.QueryMql(c.Query)))
		return m.flashNote("copied the MQL")
	case "scan-ask":
		if c := p.selectedCheck(); c != nil && sp.check >= 0 {
			if m.agent.busy {
				return m.askFinding(c, "") // it says to wait; the check stays open
			}
			if !m.paneSplit() {
				m.details = nil // the chat, over the screen
			}
			m.focusPane(false)
			return m.askFinding(c, "")
		}
		about := "the scan"
		if e != nil {
			about = strings.ToLower(e.text[:1]) + e.text[1:]
			if e.scan != nil {
				about += " (" + e.scan.summary + ")"
			}
		}
		a := m.agent
		a.mql = false
		text := []rune("About " + about + ": ")
		a.setInput(text, len(text))
		if !m.paneSplit() {
			m.details = nil
		}
		m.focusPane(false)
	case "scan-again":
		if s == nil || s.conn.Name == "" {
			m.flashNote("these results come from a file: there is nothing to scan again")
			return nil
		}
		return func() tea.Msg { return openFormMsg{conn: s.conn, values: s.values, mode: s.Mode} }
	case "scan-json":
		if s == nil || s.Report == nil {
			return nil
		}
		coll := s.Report
		m.confirm("Write these results, findings and all, to a JSON file in the current directory?", "Write",
			func() tea.Msg {
				name, err := exportReport(coll, "json")
				return exportDoneMsg{name, err}
			})
	case "scan-csv":
		data, err := sp.checksCSV(p.filter)
		if err != nil {
			m.note(err.Error())
			return nil
		}
		m.confirm("Write the checks listed to a CSV file in the current directory?", "Write",
			func() tea.Msg {
				name, err := writeNew("cnspec-checks-"+now().Format("20060102-150405")+".csv", data)
				return exportDoneMsg{name, err}
			})
	}
	return nil
}

// viewStates are the agent's names of the states the tags have.
var viewStates = map[string]string{"failed": "failed", "passed": "passed", "error": "errored", "skipped": "skipped"}

// show sets the pane on a scan to what the agent asks for: the state, the
// severities from the minimum up, the text, and the check open.
func (p *detailPane) show(v agent.View) error {
	sp := p.scan
	if sp == nil {
		return fmt.Errorf("no results yet")
	}
	on := map[string]bool{}
	if v.Status != "" {
		st, ok := viewStates[v.Status]
		if !ok {
			return fmt.Errorf("the results show no %s checks; ask for failed, passed, error or skipped", v.Status)
		}
		on[tagState+st] = true
	}
	if v.Severity != "" {
		for _, sev := range scanSevs {
			if agent.SeverityRank(sev) >= agent.SeverityRank(v.Severity) {
				on[tagSev+sev] = true
			}
		}
	}
	check := -1
	if v.CheckMrn != "" {
		check = slices.IndexFunc(sp.checks, func(c agent.CheckData) bool {
			return c.MRN() == v.CheckMrn && (v.AssetMrn == "" || c.AssetMrn == v.AssetMrn)
		})
		if check < 0 {
			return fmt.Errorf("the results on screen do not show that check")
		}
	}
	filter := v.Text
	if v.AssetMrn != "" && v.CheckMrn == "" && filter == "" && sp.assets > 1 {
		i := slices.IndexFunc(sp.checks, func(c agent.CheckData) bool { return c.AssetMrn == v.AssetMrn })
		if i < 0 {
			return fmt.Errorf("the results on screen have no such asset")
		}
		filter = sp.checks[i].Asset
	}
	sp.on, sp.check, sp.back, sp.group, sp.chips = on, check, 0, false, false
	p.filter, p.editing, p.cur, p.top = filter, false, 0, 0
	return nil
}

// menuOver draws the open dropdown over the pane's lines, under its button,
// like the completion popup: it never moves what is below. Its items are
// the first tap targets.
func (p *detailPane) menuOver(out []string, w int) []string {
	sp := p.scan
	items := sp.menuItems()
	at := slices.IndexFunc(p.hits, func(h hit) bool { return h.act == "scan-menu:"+sp.menu })
	if len(items) == 0 || at < 0 {
		return out
	}
	btn := p.hits[at]
	iw := 0
	for _, it := range items {
		iw = max(iw, ansi.StringWidth(it.label))
	}
	bw := min(iw+4, w)
	x := max(min(btn.x0, w-bw), 0)
	var lines []string
	for i, it := range items {
		l := it.label + strings.Repeat(" ", max(iw-ansi.StringWidth(it.label), 0))
		if i == sp.sel {
			l = stylePrimary.Render(l)
		}
		lines = append(lines, l)
	}
	frame := strings.Split(box(lines, bw, len(lines)+2, "", "", "", true), "\n")
	y := btn.y + 1
	for len(out) < y+len(frame) {
		out = append(out, "")
	}
	var hits []hit
	for i, l := range frame {
		out[y+i] = spliceCells(out[y+i], l, x, w)
		if i > 0 && i <= len(items) {
			hits = append(hits, hit{y + i, x, x + bw, fmt.Sprintf("scan-pick:%d", i-1)})
		}
	}
	p.hits = append(hits, p.hits...)
	return out
}
