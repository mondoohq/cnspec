// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"go.mondoo.com/cnspec/cli/launcher/forms"
)

// The connector form is a modal over the dimmed catalog, as tall as its
// fields: the connector's icon, name and the command it will run, the
// fields, the help of the current field, and Cancel and Scan at the bottom
// right. On a narrow screen, such as a phone, it takes the full width,
// puts each label above its value and splits the width between the
// buttons.

// narrowForm is the width below which the form stacks labels over values.
const narrowForm = 70

var (
	styleButton       = lipgloss.NewStyle().Padding(0, 1).Foreground(colorText).Background(lipgloss.AdaptiveColor{Light: "#E4E4EA", Dark: "#33333D"})
	styleButtonFocus  = styleButton.Bold(true).Background(lipgloss.AdaptiveColor{Light: "#DCDAFF", Dark: "#3D3A7A"})
	stylePrimary      = lipgloss.NewStyle().Padding(0, 1).Bold(true).Foreground(lipgloss.Color("#FFFFFF")).Background(lipgloss.Color("#5A56E0"))
	stylePrimaryFocus = stylePrimary.Underline(true).Background(lipgloss.Color("#7471F5"))
)

// formView is the modal as drawn, with what each part of it hits.
type formView struct {
	x, y, w, h int      // the modal on screen
	lines      []string // the modal, border included
	field      map[int]int
	value      map[int][2]int // a value's columns, by line
	buttons    int            // the line of the buttons
	cancel     [2]int
	connect    [2]int
	scan       [2]int
	back       [2]int // ‹ Back on the first line, on a phone
	chips      []chipAt
	chipLine   int
}

// chipAt is a suggestion on screen: its columns and which one it is.
type chipAt struct{ x0, x1, opt int }

// chips is the focused field's suggestions from column x, those that fit
// in w, the one in the field marked.
func (f *formModel) chips(x, w int) (string, []chipAt) {
	line := strings.Repeat(" ", x)
	var at []chipAt
	for i, o := range f.options[f.cursor] {
		label := " " + o + " "
		cw := ansi.StringWidth(label)
		if x+cw > w {
			break
		}
		st := styleButton
		if o == f.input.Value() {
			st = styleSelect
		}
		line += st.Render(label) + " "
		at = append(at, chipAt{x + 2, x + 2 + cw, i})
		x += cw + 1
	}
	return line, at
}

// preview is the command the form runs now, for the modal's title.
func (f *formModel) preview() string {
	c, err := buildCommand(f.conn, f.fields, f.currentValues(), f.visible)
	c.mode, c.bundles = f.mode, f.bundles
	if c.mode == "scan" {
		c.mode = ""
	}
	argv := []string{modeOf(c), f.conn.Name}
	if err == nil {
		argv = c.argv()
	}
	return showHidden(visible("cnspec " + strings.Join(argv, " ")))
}

// currentValues are the values with the one being typed.
func (f *formModel) currentValues() []string {
	vs := append([]string{}, f.values...)
	if f.typed(f.cursor) {
		vs[f.cursor] = f.input.Value()
	}
	return vs
}

func (f *formModel) render(sw, sh int, subtitle string) formView {
	narrow := sw < narrowForm
	w := min(sw-4, 80)
	if narrow {
		w = sw - 2
	}
	w = max(w, 20)
	inner := w - 4

	icon := cardIcon(entry{Connector: f.conn, title: titleOf(f.conn)})
	iw := ansi.StringWidth(icon[0]) + 1
	back := "" // a phone has no esc: ‹ Back, as on every other screen
	if narrow {
		back = styleAccent.Render(headerBack) + "  "
	}
	head := []string{
		icon[0] + " " + back + styleStrong.Render(ansi.Truncate(titleOf(f.conn), inner-iw-ansi.StringWidth(back), "…")),
		icon[1] + " " + ansi.Truncate(subtitle, inner-iw, "…"),
		icon[2] + " " + styleKey.Render(ansi.Truncate(f.preview(), inner-iw, "…")),
		"",
	}

	// the fields, each with its line
	labelW := 0
	for _, fd := range f.fields {
		labelW = max(labelW, ansi.StringWidth(fd.Label)+1)
	}
	labelW = min(labelW, 28, inner/2)
	type fieldLine struct {
		text  string
		field int
		value [2]int   // columns of the value inside the box, or zero
		chips []chipAt // the suggestions on the line, for a tap
	}
	var body []fieldLine
	at := 0
	values := f.currentValues()
	cmdAt, cmdEnd, cmdKey := -1, -1, "" // the lines of a value that runs as a command
	section := ""
	for i, fd := range f.fields {
		if !f.visible(i) {
			continue
		}
		if fd.Section != section {
			if section != "" {
				body = append(body, fieldLine{"", -1, [2]int{}, nil})
			}
			section = fd.Section
			body = append(body, fieldLine{styleSection.Render(section), -1, [2]int{}, nil})
		}
		label := fd.Label
		if fd.Required {
			label += "*"
		}
		marker, ls := "  ", lipgloss.NewStyle()
		if i == f.cursor {
			marker, ls = styleAccent.Render("▌ "), styleTitle
			at = len(body)
		}
		v := f.valueView(i)
		vw := ansi.StringWidth(v)
		x := 2 + labelW + 1
		if narrow {
			x = 4
			body = append(body, fieldLine{marker + ls.Render(truncate(label, inner-2)), i, [2]int{}, nil})
			body = append(body, fieldLine{marker + "  " + ansi.Truncate(v, inner-4, "…"), i, [2]int{4, 4 + min(vw, inner-4)}, nil})
		} else {
			body = append(body, fieldLine{marker + ls.Render(fmt.Sprintf("%-*s ", labelW, truncate(label, labelW))) + ansi.Truncate(v, inner-x, "…"), i, [2]int{x, x + min(vw, inner-x)}, nil})
		}
		if forms.RunsCommand(f.conn, fd) && strings.TrimSpace(values[i]) != "" {
			cmdAt, cmdKey = len(body)-1, fmt.Sprint(inner, " ", values[i])
			// one that is cut on its line shows whole under it
			if full := showHidden(visible(values[i])); ansi.StringWidth(full) > inner-x {
				for _, l := range strings.Split(ansi.Hardwrap(full, inner-4, true), "\n") {
					body = append(body, fieldLine{"    " + styleKey.Render(l), i, [2]int{}, nil})
				}
			}
			cmdEnd = len(body)
		}
	}
	// a text field with suggestions shows them under it, as chips to tap
	if f.cursor < len(f.fields) && f.typed(f.cursor) && len(f.options[f.cursor]) > 0 {
		x := 2 + labelW + 1
		if narrow {
			x = 4
		}
		line, chips := f.chips(x, inner)
		under := at + 1 + map[bool]int{true: 1}[narrow]
		body = slices.Insert(body, under, fieldLine{line, f.cursor, [2]int{}, chips})
		if under <= cmdAt {
			cmdAt, cmdEnd = cmdAt+1, cmdEnd+1
		} else if under <= cmdEnd {
			cmdEnd++
		}
	}

	// under the fields: the field's help, an error, the buttons
	var tail []string
	if f.cursor < len(f.fields) {
		if d := f.fields[f.cursor].Desc; d != "" {
			tail = append(tail, "")
			desc := strings.Split(styleDim.Width(inner).Render(d), "\n")
			tail = append(tail, desc[:min(len(desc), 3)]...)
		}
	}
	var runs []string // stays on screen however small it is
	for i, fd := range f.fields {
		if f.visible(i) && forms.RunsCommand(f.conn, fd) && strings.TrimSpace(f.values[i]) != "" {
			line := styleWarn.Render(ansi.Truncate("⚠ "+fd.Label+" runs as a command on this computer: check it", inner, "…"))
			runs = append(runs, line)
			tail = append(tail, "", line)
		}
	}
	if f.err != "" {
		tail = append(tail, "", styleError.Render(ansi.Truncate(f.err, inner, "…")))
	}
	tail = append(tail, "")
	buttons, spans := f.buttons(inner, narrow)
	scan, connect, cancel := spans[0], spans[1], spans[2]
	tail = append(tail, buttons)

	// fit the height: scroll the fields, then drop the help
	maxH := max(sh-1, 8) // the last line is the key help
	room := maxH - 2 - len(head) - len(tail)
	if room < min(len(body), 2) && len(tail) > 2 {
		tail = tail[len(tail)-2:]
		if f.err != "" {
			tail = append([]string{styleError.Render(ansi.Truncate(f.err, inner, "…"))}, tail...)
		}
		tail = append(runs, tail...)
		room = maxH - 2 - len(head) - len(tail)
	}
	room = max(room, 1)
	start := 0
	if len(body) > room {
		start = max(0, min(at-room/2, len(body)-room))
		if f.proposed && cmdEnd > start+room { // the command first; its end from its field
			if f.onButton() {
				start = min(cmdAt, len(body)-room)
			} else if f.cursor == body[cmdAt].field {
				start = cmdEnd - room
			}
		}
		if f.scrolled { // where the wheel scrolled to
			start = max(0, min(f.top, len(body)-room))
		}
	}
	f.top = start
	end := min(start+room, len(body))
	if cmdKey != f.cmdKey {
		f.cmdKey, f.cmdRead = cmdKey, 0
	}
	if next := cmdAt + f.cmdRead; start <= next && end > next {
		f.cmdRead = end - cmdAt
	}
	f.cmdUnread = cmdAt+f.cmdRead < cmdEnd

	v := formView{w: w, field: map[int]int{}, value: map[int][2]int{}}
	content := append([]string{}, head...)
	for _, fl := range body[start:end] {
		line := 1 + len(content)
		if fl.field >= 0 {
			v.field[line] = fl.field
			if fl.value[1] > 0 {
				v.value[line] = [2]int{fl.value[0] + 2, fl.value[1] + 2}
			}
			if fl.chips != nil {
				v.chips = fl.chips
				v.chipLine = line
			}
		}
		content = append(content, fl.text)
	}
	content = append(content, tail...)
	v.buttons = len(content) // the last content line, under the top border
	v.cancel = [2]int{cancel[0] + 2, cancel[1] + 2}
	v.connect = [2]int{connect[0] + 2, connect[1] + 2}
	v.scan = [2]int{scan[0] + 2, scan[1] + 2}
	if narrow {
		v.back = [2]int{2 + iw, 2 + iw + ansi.StringWidth(headerBack)}
	}
	v.h = len(content) + 2

	n, pos := 0, 0
	for i := range f.fields {
		if f.visible(i) {
			n++
			if i < f.cursor {
				pos++
			}
		}
	}
	counter := ""
	if f.cursor < len(f.fields) && n > 0 {
		counter = fmt.Sprintf("%d/%d", pos+1, n)
	}
	more := ""
	if start > 0 {
		more += "↑"
	}
	if end < len(body) {
		more += "↓"
	}
	title := "Scan"
	if mi, ok := modes[f.mode]; ok {
		title = mi.title
	} else if f.connectFirst {
		title = "Connect"
	}
	v.lines = strings.Split(box(content, w, v.h, title, counter, more, true), "\n")
	v.x = (sw - w) / 2
	v.y = max((maxH-v.h)/2, 0)
	return v
}

// buttons is the button row, Cancel · Connect · ▶ Scan, and the columns
// of each in it.
func (f *formModel) buttons(inner int, narrow bool) (string, [3][2]int) {
	run := "▶ Scan"
	if mi, ok := modes[f.mode]; ok {
		run = mi.button
	}
	labels := []string{run, "Connect", "Cancel"} // the primary one first
	styles := []lipgloss.Style{styleButton, styleButton, styleButton}
	for i, b := range f.buttonOrder() {
		primary := b == f.primaryButton()
		switch {
		case f.cursor == b && primary:
			styles[i] = stylePrimaryFocus
		case f.cursor == b:
			styles[i] = styleButtonFocus
		case primary:
			styles[i] = stylePrimary
		}
	}
	var spans [3][2]int
	if narrow {
		// the run button gets what its label needs, the others share the rest
		w := (inner - 2) / 3
		if need := ansi.StringWidth(run) + 2; need > inner-2*w-2 {
			w = (inner - 2 - need) / 2
		}
		var parts []string
		x := 0
		for i, l := range labels {
			bw := w
			if i == 0 {
				bw = inner - 2*w - 2
			}
			parts = append(parts, styles[i].Width(bw).Align(lipgloss.Center).Render(l))
			spans[i] = [2]int{x, x + bw}
			x += bw + 1
		}
		return strings.Join(parts, " "), spans
	}
	var parts []string
	total := 0
	for i, l := range labels {
		parts = append(parts, styles[i].Render(l))
		total += lipgloss.Width(parts[i])
	}
	x := max(inner-total-4, 0)
	row := strings.Repeat(" ", x)
	for i, p := range parts {
		if i > 0 {
			row += "  "
			x += 2
		}
		spans[i] = [2]int{x, x + lipgloss.Width(p)}
		row += p
		x += lipgloss.Width(p)
	}
	return row, spans
}

// overlay draws the modal over the dimmed screen behind it.
func overlay(bg string, v formView, sw, sh int) []string {
	lines := strings.Split(bg, "\n")
	for len(lines) < sh {
		lines = append(lines, "")
	}
	lines = lines[:sh]
	for i, l := range lines {
		plain := ansi.Strip(l)
		if i < v.y || i >= v.y+len(v.lines) {
			lines[i] = styleFaint.Render(plain)
			continue
		}
		left := ansi.Truncate(plain, v.x, "")
		left += strings.Repeat(" ", v.x-ansi.StringWidth(left))
		right := ansi.TruncateLeft(plain, v.x+v.w, "")
		lines[i] = styleFaint.Render(left) + v.lines[i-v.y] + styleFaint.Render(ansi.Truncate(right, max(sw-v.x-v.w, 0), ""))
	}
	return lines
}

// mouse handles a tap on the modal: on a field it focuses it, on a toggle
// or an option arrow it changes the value, on a button it presses it.
func (f *formModel) mouse(msg tea.MouseMsg, v formView) tea.Cmd {
	x, y := msg.X-v.x, msg.Y-v.y
	if step := wheel(msg); step != 0 {
		if x >= 0 && x < v.w && y >= 0 && y < v.h {
			// the wheel scrolls the fields; the focus stays
			f.scrolled, f.top = true, f.top+step
		}
		return nil
	}
	if !isClick(msg) || x < 0 || x >= v.w || y < 0 || y >= v.h {
		return nil
	}
	f.err = ""
	if y == 1 && x >= v.back[0] && x < v.back[1] {
		return func() tea.Msg { return tea.KeyMsg{Type: tea.KeyEsc} } // what esc does
	}
	if y == v.buttons {
		switch {
		case x >= v.cancel[0] && x < v.cancel[1]:
			f.focus(f.cancelButton())
			return func() tea.Msg { return cancelFormMsg{} }
		case x >= v.connect[0] && x < v.connect[1]:
			f.focus(f.connectButton())
			return f.connect()
		case x >= v.scan[0] && x < v.scan[1]:
			f.focus(f.scanButton())
			return f.submit()
		}
		return nil
	}
	if y == v.chipLine {
		for _, c := range v.chips {
			if x >= c.x0 && x < c.x1 {
				o := f.options[f.cursor][c.opt]
				f.values[f.cursor] = o
				f.input.SetValue(o)
				f.input.CursorEnd()
				return nil
			}
		}
	}
	i, ok := v.field[y]
	if !ok {
		return nil
	}
	if i != f.cursor {
		f.focus(i)
	}
	val, ok := v.value[y]
	if !ok || x < val[0] || x >= val[1] {
		return nil
	}
	switch {
	case f.fields[i].Kind == forms.KindBool:
		f.toggle()
	case len(f.options[i]) > 0 && !f.typed(i) && x < val[0]+2:
		f.cycle(-1)
	case len(f.options[i]) > 0 && !f.typed(i) && x >= val[1]-2:
		f.cycle(1)
	case len(f.options[i]) > 0 && f.typed(i) && x >= val[1]-ansi.StringWidth(f.suggestHint(i)):
		f.cycle(1)
	}
	return nil
}

// View is the modal alone, for tests.
func (f *formModel) View(width int) string {
	return strings.Join(f.render(width, 40, "").lines, "\n")
}
