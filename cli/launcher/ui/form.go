// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"go.mondoo.com/cnspec/cli/launcher/forms"
)

// formModel is a connector's form: one row per field, edited in a single
// textinput that follows the cursor, then the Scan and Cancel buttons.
type formModel struct {
	// mode is what the primary button runs: scan when empty, or vuln,
	// sbom, aibom or discover; bundles narrow a scan to some policies.
	mode    string
	bundles []string
	conn    forms.Connector
	fields  []forms.Field
	values  []string
	// options are each field's choices: the declared ones plus picker values.
	options [][]string
	cursor  int // index into fields, or scanButton() or cancelButton()
	// top is the first field line shown; scrolled is set while the wheel
	// decides it, until a key brings the focused field back into view
	top      int
	scrolled bool
	input    textinput.Model
	err      string
	// initial are the values the form opened with, to tell user edits.
	initial []string
	// replace is set once the form said a scan runs: ▶ Scan again stops
	// it.
	replace bool
	// connectFirst is a form opened to connect a target, from + Connect a
	// target… or by an agent that asked to connect: Connect is its primary
	// button, and what enter on the last field does.
	connectFirst bool
	// proposed is a form an agent filled in. A command in it runs only once
	// all of it was on screen: cmdKey is the command as last drawn, cmdRead
	// how many of its lines were shown, from the first, and cmdUnread that
	// some were not.
	proposed  bool
	cmdKey    string
	cmdRead   int
	cmdUnread bool
}

// dirty reports whether the user changed a value since the form opened.
func (f *formModel) dirty() bool {
	return !slices.Equal(f.currentValues(), f.initial)
}

// startScanMsg asks the launcher to run the form; replace stops a scan
// that runs, once the user agreed to.
type startScanMsg struct {
	cmd     command
	replace bool
}

// cancelFormMsg closes the form without scanning.
type cancelFormMsg struct{}

// The buttons follow the fields, in their order on screen: ▶ Scan,
// Connect (to the target, without a scan), Cancel.
func (f *formModel) scanButton() int    { return len(f.fields) }
func (f *formModel) connectButton() int { return len(f.fields) + 1 }
func (f *formModel) cancelButton() int  { return len(f.fields) + 2 }

// buttonOrder is the button row, left to right.
func (f *formModel) buttonOrder() []int {
	return []int{f.scanButton(), f.connectButton(), f.cancelButton()}
}
func (f *formModel) onButton() bool { return f.cursor >= len(f.fields) }

func newForm(c forms.Connector, pick func(source string) []string) *formModel {
	fields, _ := forms.Build(c)
	f := &formModel{conn: c, fields: fields, values: make([]string, len(fields)), options: make([][]string, len(fields))}
	for i, fd := range fields {
		f.options[i] = fd.Options
		if fd.Source != "" && pick != nil {
			for _, v := range pick(fd.Source) {
				if !slices.Contains(f.options[i], v) {
					f.options[i] = append(f.options[i], v)
				}
			}
			if len(f.options[i]) > 0 && fd.Kind == forms.KindText {
				f.fields[i].Kind = forms.KindChoice
			}
		}
		switch {
		case fd.Kind == forms.KindBool:
			f.values[i] = strconv.FormatBool(fd.Default == "true")
		case fd.Strict && len(fd.Options) > 0:
			f.values[i] = fd.Options[0]
		}
	}
	f.input = textinput.New()
	f.input.Prompt = ""
	f.focus(f.next(-1, 1))
	f.initial = slices.Clone(f.values)
	return f
}

// visible reports whether a field applies, given the selector it depends on.
func (f *formModel) visible(i int) bool {
	fd := f.fields[i]
	if len(fd.ShowIf) == 0 || fd.DependsOn < 0 || fd.DependsOn >= len(f.values) {
		return true
	}
	return slices.Contains(fd.ShowIf, f.values[fd.DependsOn])
}

// next returns the next visible row from i in direction dir: the fields,
// then the buttons; i itself if there is none.
func (f *formModel) next(i, dir int) int {
	for j := i + dir; j >= 0 && j <= f.cancelButton(); j += dir {
		if j >= len(f.fields) || f.visible(j) {
			return j
		}
	}
	return max(i, 0)
}

func (f *formModel) typed(i int) bool {
	return i < len(f.fields) && f.fields[i].Kind != forms.KindBool && !f.fields[i].Strict
}

func (f *formModel) focus(i int) {
	if f.typed(f.cursor) {
		f.values[f.cursor] = f.input.Value()
	}
	f.cursor = i
	f.input.Blur()
	if f.typed(i) {
		f.input.SetValue(f.values[i])
		f.input.CursorEnd()
		f.input.EchoMode = textinput.EchoNormal
		if f.fields[i].Secret {
			f.input.EchoMode = textinput.EchoPassword
		}
		f.input.Focus()
	}
}

// cycle moves a choice field to its next or previous option.
func (f *formModel) cycle(dir int) {
	opts := f.options[f.cursor]
	if len(opts) == 0 {
		return
	}
	i := slices.Index(opts, f.values[f.cursor])
	i = ((i+dir)%len(opts) + len(opts)) % len(opts)
	f.values[f.cursor] = opts[i]
	if f.typed(f.cursor) {
		f.input.SetValue(opts[i])
		f.input.CursorEnd()
	}
}

func (f *formModel) Update(msg tea.Msg) tea.Cmd {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		var cmd tea.Cmd
		f.input, cmd = f.input.Update(msg)
		return cmd
	}
	f.scrolled = false
	f.err = ""
	switch key.String() {
	case "shift+tab":
		f.focus(f.next(f.cursor, -1))
		return nil
	case "up", "down", "alt+left", "alt+right":
		if f.typed(f.cursor) && len(f.options[f.cursor]) > 0 { // the suggestions
			f.cycle(map[string]int{"up": -1, "down": 1, "alt+left": -1, "alt+right": 1}[key.String()])
			return nil
		}
		if key.String() == "up" {
			f.focus(f.next(f.cursor, -1))
			return nil
		}
		if key.String() != "down" {
			return nil
		}
		fallthrough
	case "tab": // through the fields and every button, then around
		if f.cursor == f.cancelButton() {
			f.focus(f.next(-1, 1))
			return nil
		}
		f.focus(f.next(f.cursor, 1))
		return nil
	case "ctrl+r":
		return f.submit()
	case "ctrl+t":
		return f.connect()
	case "enter":
		switch {
		case f.cursor == f.scanButton():
			return f.submit()
		case f.cursor == f.cancelButton():
			return func() tea.Msg { return cancelFormMsg{} }
		case f.cursor == f.connectButton():
			return f.connect()
		}
		n := f.next(f.cursor, 1)
		if n >= len(f.fields) {
			if f.connectFirst {
				return f.connect() // enter on the last field connects
			}
			return f.submit() // enter on the last field runs ▶ Scan
		}
		f.focus(n)
		return nil
	case "left", "right":
		if f.onButton() {
			order := f.buttonOrder()
			i := slices.Index(order, f.cursor) + map[string]int{"left": -1, "right": 1}[key.String()]
			f.focus(order[min(max(i, 0), len(order)-1)])
			return nil
		}
		if len(f.options[f.cursor]) > 0 && !f.typed(f.cursor) { // a text field moves its cursor
			f.cycle(map[string]int{"left": -1, "right": 1}[key.String()])
			return nil
		}
	case " ":
		if !f.onButton() && f.fields[f.cursor].Kind == forms.KindBool {
			f.toggle()
			return nil
		}
	}
	if !f.typed(f.cursor) {
		return nil
	}
	var cmd tea.Cmd
	f.input, cmd = f.input.Update(msg)
	return cmd
}

// focusStart focuses the first required field left empty, or the primary
// button when there is none: a form that needs nothing runs with one enter.
func (f *formModel) focusStart() {
	for i, fd := range f.fields {
		if fd.Required && f.visible(i) && strings.TrimSpace(f.values[i]) == "" {
			f.focus(i)
			return
		}
	}
	f.focus(f.primaryButton())
}

// primaryButton is the button the form is for: Connect when it was opened
// to connect, ▶ Scan otherwise.
func (f *formModel) primaryButton() int {
	if f.connectFirst {
		return f.connectButton()
	}
	return f.scanButton()
}

func (f *formModel) toggle() {
	on, _ := strconv.ParseBool(f.values[f.cursor])
	f.values[f.cursor] = strconv.FormatBool(!on)
}

// command is what the form runs with its current values.
func (f *formModel) command() (command, error) {
	if f.typed(f.cursor) {
		f.values[f.cursor] = f.input.Value()
	}
	return buildCommand(f.conn, f.fields, f.values, f.visible)
}

// unread tells whether the form holds a command that an agent proposed and
// that was not on screen in full yet; the form then says so.
func (f *formModel) unread() bool {
	if f.proposed && f.cmdUnread {
		f.err = "read the command to its end first: scroll the form, or make the window larger"
		return true
	}
	return false
}

// submit starts the scan, or shows why the form cannot run yet.
func (f *formModel) submit() tea.Cmd {
	if f.unread() {
		return nil
	}
	cmd, err := f.command()
	if err != nil {
		f.err = err.Error()
		return nil
	}
	cmd.mode, cmd.bundles = f.mode, f.bundles
	if cmd.mode == "scan" {
		cmd.mode = ""
	}
	replace := f.replace
	return func() tea.Msg { return startScanMsg{cmd: cmd, replace: replace} }
}

// connect connects to the form's target, without a scan.
func (f *formModel) connect() tea.Cmd {
	if f.unread() {
		return nil
	}
	cmd, err := f.command()
	if err != nil {
		f.err = err.Error()
		return nil
	}
	return func() tea.Msg { return connectMsg{cmd} }
}

func (f *formModel) valueView(i int) string {
	fd := f.fields[i]
	v := f.values[i]
	switch {
	case fd.Kind == forms.KindBool:
		if v == "true" {
			return styleAccent.Render("[x]")
		}
		return "[ ]"
	case i == f.cursor && f.typed(i):
		v = f.input.View()
	case fd.Secret && v != "":
		v = strings.Repeat("•", min(len(v), 12))
	case v == "" && i != f.cursor:
		v = styleFaint.Render("—")
	default:
		v = showHidden(visible(v))
	}
	switch {
	case len(f.options[i]) == 0:
	case !f.typed(i): // a select field: the arrows pick
		arrows := styleDim
		if i == f.cursor {
			arrows = styleAccent
		}
		v = arrows.Render("◂ ") + v + arrows.Render(" ▸")
	case i == f.cursor: // a text field with suggestions, e.g. known hosts
		v += styleDim.Render(f.suggestHint(i))
	}
	return v
}

// suggestHint follows a focused text field with suggestions; a tap on it
// shows the next one.
func (f *formModel) suggestHint(i int) string {
	n := len(f.options[i])
	return fmt.Sprintf("  ↑↓ %d %s", n, plural(n, "suggestion", "suggestions"))
}

func truncate(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// prefill sets fields by label or flag name, for a form opened with values.
func (f *formModel) prefill(values map[string]string) {
	for name, v := range values {
		for i, fd := range f.fields {
			if fd.Label == name || (fd.Flag != "" && fd.Flag == name) {
				f.values[i] = v
			}
		}
	}
	if f.typed(f.cursor) {
		f.input.SetValue(f.values[f.cursor])
		f.input.CursorEnd()
	}
	f.initial = slices.Clone(f.values)
}
