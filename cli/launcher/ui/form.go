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
// textinput that follows the cursor, and a Scan row at the end.
type formModel struct {
	conn   forms.Connector
	fields []forms.Field
	values []string
	// options are each field's choices: the declared ones plus picker values.
	options [][]string
	cursor  int // index into fields; len(fields) is the Scan row
	input   textinput.Model
	err     string
}

// startScanMsg asks the launcher to run the form.
type startScanMsg struct{ cmd command }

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

// next returns the next visible row from i in direction dir, or i if none.
func (f *formModel) next(i, dir int) int {
	for j := i + dir; j >= 0 && j <= len(f.fields); j += dir {
		if j == len(f.fields) || f.visible(j) {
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
	f.err = ""
	onScan := f.cursor == len(f.fields)
	switch key.String() {
	case "up", "shift+tab":
		f.focus(f.next(f.cursor, -1))
		return nil
	case "down", "tab":
		f.focus(f.next(f.cursor, 1))
		return nil
	case "ctrl+r":
		onScan = true
	case "enter":
		if !onScan {
			f.focus(f.next(f.cursor, 1))
			return nil
		}
	case "left", "right":
		if !onScan && len(f.options[f.cursor]) > 0 {
			f.cycle(map[string]int{"left": -1, "right": 1}[key.String()])
			return nil
		}
	case " ":
		if !onScan && f.fields[f.cursor].Kind == forms.KindBool {
			on, _ := strconv.ParseBool(f.values[f.cursor])
			f.values[f.cursor] = strconv.FormatBool(!on)
			return nil
		}
	}
	if onScan {
		if f.typed(f.cursor) {
			f.values[f.cursor] = f.input.Value()
		}
		cmd, err := buildCommand(f.conn, f.fields, f.values, f.visible)
		if err != nil {
			f.err = err.Error()
			return nil
		}
		return func() tea.Msg { return startScanMsg{cmd} }
	}
	if !f.typed(f.cursor) {
		return nil
	}
	var cmd tea.Cmd
	f.input, cmd = f.input.Update(msg)
	return cmd
}

func (f *formModel) View(width int) string {
	var b strings.Builder
	b.WriteString(styleTitle.Render(f.conn.Name) + "  " + styleDim.Render(f.conn.Short) + "\n")
	section := ""
	for i, fd := range f.fields {
		if !f.visible(i) {
			continue
		}
		if fd.Section != section {
			section = fd.Section
			b.WriteString("\n" + styleSection.Render(section) + "\n")
		}
		marker := "  "
		if i == f.cursor {
			marker = styleAccent.Render("> ")
		}
		label := fd.Label
		if fd.Required {
			label += "*"
		}
		b.WriteString(marker + fmt.Sprintf("%-28s ", truncate(label, 28)) + f.valueView(i) + "\n")
	}
	scan := "  [ Scan ]"
	if f.cursor == len(f.fields) {
		scan = styleAccent.Render("> [ Scan ]")
	}
	b.WriteString("\n" + scan + "\n")
	if f.cursor < len(f.fields) {
		if d := f.fields[f.cursor].Desc; d != "" {
			b.WriteString("\n" + styleDim.Width(max(width-2, 20)).Render(d) + "\n")
		}
	}
	if f.err != "" {
		b.WriteString("\n" + styleError.Render(f.err) + "\n")
	}
	return b.String()
}

func (f *formModel) valueView(i int) string {
	fd := f.fields[i]
	v := f.values[i]
	switch {
	case fd.Kind == forms.KindBool:
		if v == "true" {
			return "[x]"
		}
		return "[ ]"
	case i == f.cursor && f.typed(i):
		v = f.input.View()
	case fd.Secret && v != "":
		v = strings.Repeat("•", min(len(v), 12))
	}
	if n := len(f.options[i]); n > 0 && i == f.cursor {
		v += styleDim.Render(fmt.Sprintf("  ←/→ %d options", n))
	}
	return v
}

func truncate(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}
