// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"go.mondoo.com/cnspec"
	"go.mondoo.com/cnspec/cli/launcher/forms"
)

// The catalog (connect a target, opened from home or the connection menu)
// is laid out like an integrations catalog: a Browse pane
// with the search field, Featured and the categories on the left, and the
// connectors of the selection on the right, as cards or, when space is
// short, as a list. Typing anywhere searches.

const (
	catFeatured = "Featured"
	catAll      = "All"
)

type focusArea int

const (
	focusCatalog focusArea = iota
	focusSidebar
)

// openFormMsg opens a connector's form, with values filled in.
type openFormMsg struct {
	conn   forms.Connector
	values map[string]string
	reason string // why an agent proposed this scan
	// byAgent is a form an agent's scan tool opened; the agent hears
	// whether the user starts or cancels it.
	byAgent bool
	// connect focuses Connect: the agent asked to connect, not to scan.
	connect bool
	// mode is what the form runs: scan when empty, or vuln, sbom, aibom
	// or discover; bundles are the policies' bundles to scan with.
	mode    string
	bundles []string
}

type startModel struct {
	// connect is a catalog opened from + Connect a target…: the form of the
	// entry picked there connects, where one opened to scan (/scan) scans.
	connect bool
	compact bool      // a small screen: one-line header, short key help
	tall    bool      // a small screen with height to spare
	footer  bool      // the key help is shown
	esc     []keyHelp // what esc does, from the model
	resume  []keyHelp // the way back to a scan or results, from the model
	entries []entry
	cats    []string
	counts  map[string]int
	cat     int
	query   string
	shown   []int // indexes into entries
	sel     int   // index into shown
	top     int   // first visible row
	// sideTop is the first line of the Browse pane the wheel scrolled
	// to, or -1: it follows the category selected
	sideTop int
	// sideFrac is the Browse pane's share of the width the user dragged
	// it to, or 0; dragging is set while the splitter is dragged
	sideFrac float64
	dragging bool
	focus    focusArea
	width    int
	height   int
}

func newStart(catalog []forms.Connector) *startModel {
	s := &startModel{entries: newEntries(catalog), counts: map[string]int{}, sideTop: -1}
	s.cats = []string{catFeatured, catAll}
	for _, e := range s.entries {
		s.counts[e.Category]++
		if e.rank >= 0 {
			s.counts[catFeatured]++
		}
	}
	s.counts[catAll] = len(s.entries)
	for _, c := range append(slices.Clone(forms.CategoryOrder), "Other") {
		if s.counts[c] > 0 && !slices.Contains(s.cats, c) {
			s.cats = append(s.cats, c)
		}
	}
	s.refresh()
	return s
}

// refresh recomputes the shown entries from the query or the category.
func (s *startModel) refresh() {
	s.sel, s.top = 0, 0
	if strings.TrimSpace(s.query) != "" {
		s.shown = search(s.entries, s.query)
		return
	}
	s.shown = s.shown[:0]
	cat := s.cats[s.cat]
	for i, e := range s.entries {
		switch {
		case cat == catAll, cat == e.Category, cat == catFeatured && e.rank >= 0:
			s.shown = append(s.shown, i)
		}
	}
	if cat == catFeatured {
		slices.SortStableFunc(s.shown, func(a, b int) int { return s.entries[a].rank - s.entries[b].rank })
	}
}

func (s *startModel) setSize(w, h int) { s.width, s.height = w, h }

// selected returns the selected entry.
func (s *startModel) selected() (entry, bool) {
	if s.sel < 0 || s.sel >= len(s.shown) {
		return entry{}, false
	}
	return s.entries[s.shown[s.sel]], true
}

// layout is the geometry of the screen at its current size.
type layout struct {
	header       string
	gap          int // blank lines under the header
	sideW, mainW int
	bodyH        int
	// sideH is the Browse pane's height: less than bodyH when the logo
	// fits under it
	sideH         int
	logo          bool
	innerW        int // inside the main pane
	rows          int // visible rows of cards or list lines
	cols          int // cards per row; 1 in list mode
	cards         bool
	cardW         int
	sidebarHidden bool
	tall          bool // list entries are 3 lines, with the pixel icon
}

const cardH = 5

func (s *startModel) layout() layout {
	var l layout
	w, h := max(s.width, 1), max(s.height, 1)
	l.header = s.header(w, h) // Browse and the catalog right under it
	used := lipgloss.Height(l.header) + l.gap
	if s.footer {
		used++
	}
	l.bodyH = max(h-used, 0)
	l.sideW = min(max(w*28/100, 24), 32)
	if s.sideFrac > 0 {
		l.sideW = clampSide(int(s.sideFrac*float64(w)+0.5), w)
	}
	if w < 70 {
		l.sideW, l.sidebarHidden = 0, true
	}
	l.sideH = l.bodyH
	// the logo under the categories, only where it fits: decoration
	logoW, logoH := lipgloss.Width(cnspec.Logo), lipgloss.Height(cnspec.Logo)
	if !l.sidebarHidden && !s.compact && l.sideW >= logoW {
		if need := s.sideLines() + 2; l.bodyH-need >= logoH+2 {
			l.sideH, l.logo = l.bodyH-logoH-1, true
		}
	}
	l.mainW = w - l.sideW
	if !l.sidebarHidden {
		l.mainW-- // gap
	}
	l.innerW = l.mainW - 4
	innerH := l.bodyH - 2
	if l.sidebarHidden {
		innerH -= 3 // the search field, the category chips and a gap
	}
	const minCard = 32
	l.cols = max((l.innerW+1)/(minCard+1), 1)
	if l.cols >= 2 && innerH/cardH >= 2 {
		l.cards = true
		l.cardW = (l.innerW - (l.cols - 1)) / l.cols
		l.rows = innerH / cardH
	} else {
		l.cols, l.rows = 1, max(innerH, 1)
		if innerH >= 9 && len(cardIcon(entry{})) == 3 && ansi.StringWidth(cardIcon(entry{})[0]) == iconSize {
			l.tall, l.rows = true, innerH/3
		}
	}
	return l
}

// header is the one line every screen has: the badge and the crumbs, the
// chip on the right (drawn over it by the model). The count is in the
// catalog's title, the keys in the footer.
func (s *startModel) header(w, h int) string {
	if s.compact {
		return compactHeader(w, s.viewTitle(), true) // the catalog is over home
	}
	return strings.Split(screenHeader(w, []string{homeCrumb, "Connect", s.viewTitle()}, ""), "\n")[0]
}

func (s *startModel) viewTitle() string {
	if s.query != "" {
		return "Search"
	}
	return s.cats[s.cat]
}

// panes in the order tab moves through them.
func (s *startModel) panes() []focusArea {
	if s.layout().sidebarHidden {
		return []focusArea{focusCatalog}
	}
	return []focusArea{focusSidebar, focusCatalog}
}

func (s *startModel) cycle(d int) {
	ps := s.panes()
	i := max(slices.Index(ps, s.focus), 0)
	s.focus = ps[((i+d)%len(ps)+len(ps))%len(ps)]
}

func (s *startModel) Update(msg tea.Msg) tea.Cmd {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	switch key.String() {
	case "tab":
		s.cycle(1)
		return nil
	case "shift+tab":
		s.cycle(-1)
		return nil
	}
	if s.focus == focusSidebar {
		return s.updateSidebar(key)
	}
	return s.updateCatalog(key)
}

// typed edits the search with the key, from the Browse pane or the
// catalog, and moves the focus to the matches; it reports whether it used
// the key.
func (s *startModel) typed(key tea.KeyMsg) bool {
	switch {
	case key.String() == "backspace":
		if r := []rune(s.query); len(r) > 0 {
			s.query = string(r[:len(r)-1])
			s.refresh()
		}
	case key.String() == "ctrl+u":
		s.query = ""
		s.refresh()
	case key.String() == "/":
		// search is always on: just type
	case key.Type == tea.KeyRunes && !key.Alt:
		for _, r := range key.Runes {
			if unicode.IsPrint(r) {
				s.query += string(r)
			}
		}
		s.refresh()
	case key.Type == tea.KeySpace && s.query != "":
		s.query += " "
		s.refresh()
	default:
		return false
	}
	s.focus = focusCatalog
	return true
}

func (s *startModel) updateCatalog(key tea.KeyMsg) tea.Cmd {
	l := s.layout()
	switch key.String() {
	case "enter":
		if e, ok := s.selected(); ok {
			return openEntry(e, s.connect)
		}
	case "left", "right":
		if l.sidebarHidden && !l.cards {
			s.switchCategory(map[string]int{"left": -1, "right": 1}[key.String()])
			return nil
		}
		if key.String() == "right" {
			if s.sel%l.cols < l.cols-1 {
				s.move(1, l)
			}
			return nil
		}
		if s.sel%l.cols == 0 || len(s.shown) == 0 {
			if !l.sidebarHidden {
				s.focus = focusSidebar
			}
			return nil
		}
		s.move(-1, l)
	case "up":
		s.move(-l.cols, l)
	case "down":
		s.move(l.cols, l)
	case "pgup":
		s.move(-l.cols*l.rows, l)
	case "pgdown":
		s.move(l.cols*l.rows, l)
	case "home":
		s.move(-len(s.shown), l)
	case "end":
		s.move(len(s.shown), l)
	default:
		s.typed(key)
	}
	return nil
}

func (s *startModel) updateSidebar(key tea.KeyMsg) tea.Cmd {
	switch key.String() {
	case "up", "down":
		d := map[string]int{"up": -1, "down": 1}[key.String()]
		s.cat, s.sideTop = min(max(s.cat+d, 0), len(s.cats)-1), -1
		s.query = ""
		s.refresh()
	case "right", "enter":
		s.focus = focusCatalog
	default:
		s.typed(key)
	}
	return nil
}

// openEntry opens a connector's form: to connect, or to scan.
func openEntry(e entry, connect bool) tea.Cmd {
	return func() tea.Msg { return openFormMsg{conn: e.Connector, connect: connect} }
}

// clearSearch empties the search, keeping the category and selection.
func (s *startModel) clearSearch() {
	s.query = ""
	s.refresh()
}

// home shows the catalog as it opens: Featured, no search.
func (s *startModel) home() {
	s.query = ""
	s.cat = max(slices.Index(s.cats, catFeatured), 0)
	s.sel = 0
	s.refresh()
}

// scrollSide scrolls the Browse pane by step lines, not the selection.
func (s *startModel) scrollSide(step int, l layout) {
	all, _ := s.sidebarLines(layout{sideW: l.sideW, bodyH: 1 << 20, sideH: 1 << 20})
	inner := l.sideH - 2
	if len(all) <= inner {
		return
	}
	if s.sideTop < 0 {
		s.sideTop = min(max(s.cat+4-inner+1, 0), len(all)-inner)
	}
	s.sideTop = min(max(s.sideTop+step, 0), len(all)-inner)
}

// scroll scrolls the cards by step rows, not the selection.
func (s *startModel) scroll(step int, l layout) {
	rows := (len(s.shown) + l.cols - 1) / max(l.cols, 1)
	s.top = min(max(s.top+step, 0), max(rows-l.rows, 0))
}

// move moves the selection by d entries and scrolls it into view.
func (s *startModel) move(d int, l layout) {
	if len(s.shown) == 0 {
		return
	}
	s.sel = min(max(s.sel+d, 0), len(s.shown)-1)
	s.sideTop = -1
	row := s.sel / l.cols
	if row < s.top {
		s.top = row
	}
	if row >= s.top+l.rows {
		s.top = row - l.rows + 1
	}
}

func (s *startModel) View() string {
	l := s.layout()
	main := s.mainView(l)
	body := main
	if !l.sidebarHidden {
		body = lipgloss.JoinHorizontal(lipgloss.Top, s.sidebarView(l), " ", main)
	}
	parts := append(strings.Split(l.header, "\n"), make([]string, l.gap)...)
	parts = append(parts, fit(strings.Split(body, "\n"), max(s.width, 1), l.bodyH)...)
	if s.footer {
		parts = append(parts, s.helpLine(l))
	}
	return strings.Join(parts, "\n")
}

func (s *startModel) helpLine(l layout) string {
	w := max(s.width, 1)
	var keys []keyHelp
	switch s.focus {
	case focusSidebar:
		keys = []keyHelp{{"↑↓", "category", 9}, {"→", "connectors", 8}, {"type", "search", 7}}
	default:
		move := "↑↓"
		if l.cards {
			move = "↑↓←→"
		}
		keys = []keyHelp{{move, "move", 9}, {"enter", "open", 10}, {"type", "search", 7}}
		switch {
		case s.query != "":
		case l.sidebarHidden && !l.cards:
			keys[0].key = "↑↓"
			keys = append(keys, keyHelp{"←→", "category", 5})
		default:
			keys = append(keys, keyHelp{"←", "categories", 5})
		}
	}
	keys = append(append(s.esc, keys...), s.resume...)
	keys = append(keys, keyHelp{"tab", "next", 6}, keyHelp{"ctrl+c", "quit", 10}, selectHelp)
	return helpLine(keys, w, s.compact)
}

func (s *startModel) sidebarView(l layout) string {
	lines, _ := s.sidebarLines(l)
	b := box(lines, l.sideW, l.sideH, "Browse", "", "", s.focus == focusSidebar || s.dragging)
	if l.logo {
		b += "\n\n" + styleFaint.Render(cnspec.Logo)
	}
	return b
}

// sidebarLines are the visible lines of the Browse pane, and for each the
// category it shows, or -1.
func (s *startModel) sidebarLines(l layout) ([]string, []int) {
	w := l.sideW - 4 // border and padding
	var b []string
	var at []int
	b, at = append(b, s.searchField(w), styleBorder.Render(strings.Repeat("─", w))), append(at, -1, -1)
	searching := s.query != ""
	all := slices.Index(s.cats, catAll)
	for i, c := range s.cats {
		if i == all+1 {
			b, at = append(b, styleBorder.Render(strings.Repeat("─", w))), append(at, -1)
		}
		n := strconv.Itoa(s.counts[c])
		name := c
		name = ansi.Truncate(name, w-len(n)-1, "…")
		pad := strings.Repeat(" ", max(w-ansi.StringWidth(name)-len(n), 1))
		at = append(at, i)
		switch {
		case i == s.cat && searching:
			b = append(b, styleDim.Render(name+pad+n))
		case i == s.cat && s.focus == focusSidebar:
			b = append(b, styleSelect.Render(name+pad+n))
		case i == s.cat:
			b = append(b, styleTitle.Render(name)+pad+styleAccent.Render(n))
		default:
			b = append(b, name+pad+styleDim.Render(n))
		}
	}
	inner := l.sideH - 2
	if len(b) > inner { // keep the selected category in view, or where the wheel went
		from := min(max(s.cat+4-inner+1, 0), len(b)-inner)
		if s.sideTop >= 0 {
			from = min(s.sideTop, len(b)-inner)
		}
		b, at = b[from:from+inner], at[from:from+inner]
	}
	return b, at
}

// sideLines is how many lines the Browse pane's list has.
func (s *startModel) sideLines() int { return 2 + len(s.cats) + 1 }

func (s *startModel) searchField(w int) string {
	if s.query == "" {
		return styleFaint.Render("› ") + styleFaint.Italic(true).Render(ansi.Truncate("type to search", w-2, "…"))
	}
	q := []rune(s.query)
	if len(q) > w-3 {
		q = q[len(q)-(w-3):]
	}
	return styleAccent.Render("› ") + styleStrong.Render(string(q)) + styleSelect.Render(" ")
}

func (s *startModel) mainView(l layout) string {
	var lines []string
	if l.sidebarHidden {
		chips, _ := s.chips(l.innerW)
		lines = append(lines, s.searchField(l.innerW), chips, "")
	}
	switch {
	case len(s.shown) == 0:
		lines = append(lines, styleDim.Render("Nothing matches “"+s.query+"”."), styleDim.Render("Backspace edits the search, esc clears it."))
	case l.cards:
		lines = append(lines, s.cardsView(l)...)
	default:
		lines = append(lines, s.listView(l)...)
	}
	pos := ""
	if len(s.shown) > 0 {
		pos = fmt.Sprintf("%d/%d", s.sel+1, len(s.shown))
	}
	more := ""
	if s.top > 0 {
		more += "↑"
	}
	if (s.top+l.rows)*l.cols < len(s.shown) {
		more += "↓"
	}
	title := fmt.Sprintf("%s · %d of %d", s.viewTitle(), len(s.shown), len(s.entries))
	if s.query != "" {
		title = fmt.Sprintf("Matches · %d of %d", len(s.shown), len(s.entries))
	}
	return box(lines, l.mainW, l.bodyH, title, pos, more, s.focus == focusCatalog || s.dragging)
}

func (s *startModel) cardsView(l layout) []string {
	var out []string
	for r := s.top; r < s.top+l.rows; r++ {
		var cards []string
		for c := 0; c < l.cols; c++ {
			i := r*l.cols + c
			if i >= len(s.shown) {
				break
			}
			if c > 0 {
				cards = append(cards, " ")
			}
			cards = append(cards, s.card(s.entries[s.shown[i]], i == s.sel, l.cardW))
		}
		if len(cards) == 0 {
			break
		}
		out = append(out, strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, cards...), "\n")...)
	}
	return out
}

// cardTitle is the title of an entry: its featured title on the Featured
// page, else its product name.
func (s *startModel) cardTitle(e entry) string {
	if e.rank >= 0 && s.query == "" && s.cats[s.cat] == catFeatured {
		return featured[e.rank].title
	}
	return e.title
}

func (s *startModel) card(e entry, sel bool, w int) string {
	inner := w - 4
	focused := sel && s.focus == focusCatalog
	icon := cardIcon(e)
	indent := ansi.StringWidth(icon[0]) + 1
	titleW := inner - indent - ansi.StringWidth(e.Name) - 1
	name := e.Name
	if titleW < 10 {
		name, titleW = "", inner-indent
	}
	title := ansi.Truncate(s.cardTitle(e), titleW, "…")
	gap := strings.Repeat(" ", max(inner-indent-ansi.StringWidth(title)-ansi.StringWidth(name), 1))
	first := styleStrong.Render(title) + gap + styleDim.Render(name)
	if focused {
		first = styleSelect.Render(title + gap + name)
	}
	lines := []string{
		icon[0] + " " + first,
		icon[1] + " " + lipgloss.NewStyle().Foreground(categoryColor(e.Category)).Render(ansi.Truncate(e.Category, inner-indent, "…")),
		icon[2] + " " + styleDim.Render(ansi.Truncate(entryDesc(e), inner-indent, "…")),
	}
	border := lipgloss.TerminalColor(colorBorder)
	switch {
	case focused:
		border = colorAccent
	case sel:
		border = colorDim
	}
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).
		Padding(0, 1).Width(w - 2).Render(strings.Join(lines, "\n"))
}

func (s *startModel) listView(l layout) []string {
	if l.tall {
		return s.tallListView(l)
	}
	w := l.innerW
	titleW := min(max(w/3, 14), 26)
	showName := w >= 70
	var out []string
	for i := s.top; i < len(s.shown) && i < s.top+l.rows; i++ {
		e := s.entries[s.shown[i]]
		title := ansi.Truncate(s.cardTitle(e), titleW, "…")
		rest := " " + title + strings.Repeat(" ", titleW-ansi.StringWidth(title)+2)
		if showName {
			n := ansi.Truncate(e.Name, 15, "…")
			rest += n + strings.Repeat(" ", 16-ansi.StringWidth(n))
		}
		desc := entryDesc(e)
		if s.query != "" || s.cats[s.cat] == catAll || s.cats[s.cat] == catFeatured {
			desc = e.Category + " · " + desc
		}
		rest += desc
		rest = ansi.Truncate(rest, w-4, "…")
		rest += strings.Repeat(" ", max(w-4-ansi.StringWidth(rest), 0))
		switch {
		case i == s.sel && s.focus == focusCatalog:
			out = append(out, badge(e)+styleSelect.Render(rest))
		case i == s.sel:
			out = append(out, badge(e)+styleTitle.Render(rest))
		default:
			out = append(out, badge(e)+rest)
		}
	}
	return out
}

// tallListView is the list with the pixel icon: three lines an entry, for
// narrow screens such as a phone.
func (s *startModel) tallListView(l layout) []string {
	w := l.innerW
	var out []string
	for i := s.top; i < len(s.shown) && i < s.top+l.rows; i++ {
		e := s.entries[s.shown[i]]
		icon := cardIcon(e)
		tw := w - ansi.StringWidth(icon[0]) - 1
		title := ansi.Truncate(s.cardTitle(e), tw, "…")
		pad := strings.Repeat(" ", max(tw-ansi.StringWidth(title), 0))
		first := styleStrong.Render(title) + pad
		switch {
		case i == s.sel && s.focus == focusCatalog:
			first = styleSelect.Render(title + pad)
		case i == s.sel:
			first = styleTitle.Render(title) + pad
		}
		out = append(out,
			icon[0]+" "+first,
			icon[1]+" "+lipgloss.NewStyle().Foreground(categoryColor(e.Category)).Render(ansi.Truncate(e.Category, tw, "…")),
			icon[2]+" "+styleDim.Render(ansi.Truncate(entryDesc(e), tw, "…")),
		)
	}
	return out
}

// chips is the row of categories that stands in for the Browse pane on a
// narrow screen, scrolled to show the selected one, and the columns of
// each category in it. It shows whole chips only; ‹ and › take a column
// of their own when there are more chips to that side.
func (s *startModel) chips(w int) (string, [][2]int) {
	labels := make([]string, len(s.cats))
	widths := make([]int, len(s.cats))
	for i, c := range s.cats {
		labels[i] = " " + c + " "
		widths[i] = ansi.StringWidth(labels[i])
		if i == s.cat && s.query == "" {
			labels[i] = styleSelect.Render(labels[i])
		} else {
			labels[i] = styleDim.Render(labels[i])
		}
	}
	// fit chips from first on, after a ‹ when first > 0; reserve a column
	// for › when some do not fit
	fit := func(first int) int {
		x := 0
		if first > 0 {
			x = 2
		}
		last := first
		for i := first; i < len(widths); i++ {
			end := x + widths[i]
			room := w
			if i < len(widths)-1 {
				room = w - 2
			}
			if end > room {
				break
			}
			last, x = i, end+1
		}
		return last
	}
	first := 0
	for first < s.cat && fit(first) < s.cat {
		first++
	}
	last := fit(first)
	spans := make([][2]int, len(s.cats))
	for i := range spans {
		spans[i] = [2]int{-10, -10} // not on screen
	}
	var b strings.Builder
	x := 0
	if first > 0 {
		b.WriteString(styleAccent.Render("‹") + " ")
		x = 2
	}
	for i := first; i <= last && i < len(labels); i++ {
		if i > first {
			b.WriteString(" ")
			x++
		}
		spans[i] = [2]int{x, x + widths[i]}
		b.WriteString(labels[i])
		x += widths[i]
	}
	if last < len(labels)-1 {
		b.WriteString(strings.Repeat(" ", max(w-1-x, 1)) + styleAccent.Render("›"))
	}
	return ansi.Truncate(b.String(), w, ""), spans
}

// switchCategory shows the next or previous category.
func (s *startModel) switchCategory(d int) {
	s.cat, s.sideTop = (s.cat+d+len(s.cats))%len(s.cats), -1
	s.query = ""
	s.refresh()
}
