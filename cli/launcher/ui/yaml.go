// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// styledLine is a line of text with the style of each rune, nil for plain.
type styledLine struct {
	text   []rune
	styles []*lipgloss.Style
}

func (l styledLine) paint(from, to int, s *lipgloss.Style) {
	for i := from; i < to && i < len(l.styles); i++ {
		l.styles[i] = s
	}
}

// yamlKey is a line with a key: its indent with the dashes of a list, the key,
// and what follows the colon.
var yamlKey = regexp.MustCompile(`^([ ]*(?:- +)*)("[^"]*"|'[^']*'|[^\s"'#\-][^:#]*|-[^\s:#][^:#]*):(?:( +)(.*))?$`)

var (
	yamlItem   = regexp.MustCompile(`^([ ]*(?:- +)+)(.*)$`)
	yamlScalar = regexp.MustCompile(`^(?:-?[0-9][0-9.]*|true|false|null|~)$`)
	yamlBlock  = regexp.MustCompile(`^[|>][+-]?[0-9]?[+-]?(?: +#.*)?$`)
)

// yamlLines colors a policy file: keys, strings, numbers, comments, and the MQL
// of its queries as the chat colors MQL. It reads the YAML that cnspec policy
// format writes; what it does not know stays plain.
func yamlLines(src string) []styledLine {
	var out []styledLine
	block, blockMQL := -1, false // the indent of the key whose block follows
	var mql []int                // the lines of that block
	flush := func() {
		var text []string
		for _, i := range mql {
			text = append(text, string(out[i].text))
		}
		st := mqlStyles(strings.Join(text, "\n"))
		for _, i := range mql {
			n := len(out[i].text)
			copy(out[i].styles, st[:n])
			if st = st[n:]; len(st) > 0 {
				st = st[1:] // the newline
			}
		}
		mql = nil
	}
	for _, s := range strings.Split(strings.TrimRight(src, "\n"), "\n") {
		l := styledLine{text: []rune(s)}
		l.styles = make([]*lipgloss.Style, len(l.text))
		out = append(out, l)
		trimmed := strings.TrimLeft(s, " ")
		if block >= 0 {
			if trimmed == "" || len(s)-len(trimmed) > block {
				if blockMQL {
					mql = append(mql, len(out)-1)
				}
				continue
			}
			flush()
			block = -1
		}
		value, at, isMQL := "", 0, false
		if m := yamlKey.FindStringSubmatch(s); m != nil {
			lead, key := len([]rune(m[1])), len([]rune(m[2]))
			l.paint(0, lead, &hlBracket)
			l.paint(lead, lead+key, &hlResource)
			l.paint(lead+key, lead+key+1, &hlBracket)
			value, at = m[4], lead+key+1+len(m[3])
			isMQL = m[2] == "mql" || m[2] == "filters"
			if yamlBlock.MatchString(value) {
				l.paint(at, len(l.text), &hlOperator)
				block, blockMQL = lead, isMQL
				continue
			}
		} else if m := yamlItem.FindStringSubmatch(s); m != nil {
			l.paint(0, len(m[1]), &hlBracket)
			value, at = m[2], len(m[1])
		} else {
			value, at = trimmed, len(s)-len(trimmed)
		}
		switch end := at + len([]rune(value)); {
		case value == "":
		case value[0] == '#':
			l.paint(at, end, &hlComment)
		case value[0] == '"' || value[0] == '\'':
			l.paint(at, end, &hlString)
		case isMQL:
			copy(l.styles[at:], mqlStyles(value))
		case yamlScalar.MatchString(value):
			l.paint(at, end, &hlNumber)
		default:
			if i := strings.Index(value, " #"); i >= 0 {
				l.paint(at+len([]rune(value[:i])), end, &hlComment)
			}
		}
	}
	flush()
	return out
}

// wrap draws the line in rows up to w wide, broken at spaces where it can be;
// the further rows are indented like the first. Each row ends its own style.
func (l styledLine) wrap(w int) []string {
	indent := 0
	for indent < len(l.text) && l.text[indent] == ' ' {
		indent++
	}
	if indent+2 > w/2 {
		indent = 0
	}
	var out []string
	from, lead := 0, 0
	for {
		width, end, space := lead, from, -1
		for end < len(l.text) {
			cw := ansi.StringWidth(string(l.text[end]))
			if width+cw > w && end > from {
				break
			}
			if width += cw; l.text[end] == ' ' && end > from+indent {
				space = end
			}
			end++
		}
		if end < len(l.text) && space > from {
			end = space + 1
		}
		out = append(out, strings.Repeat(" ", lead)+l.draw(from, end))
		if end >= len(l.text) {
			return out
		}
		from, lead = end, indent
	}
}

// draw draws a part of the line, runes of one style at once.
func (l styledLine) draw(from, to int) string {
	var b strings.Builder
	for i := from; i < to; {
		j := i + 1
		for j < to && l.styles[j] == l.styles[i] {
			j++
		}
		if s := l.styles[i]; s != nil {
			b.WriteString(s.Render(string(l.text[i:j])))
		} else {
			b.WriteString(string(l.text[i:j]))
		}
		i = j
	}
	return b.String()
}

// comments are the comments in a file.
func comments(lines []styledLine) []string {
	var out []string
	for _, l := range lines {
		// MQL has its own, which start with //
		if n := len(l.text); n > 0 && l.styles[n-1] == &hlComment {
			i := n
			for i > 0 && l.styles[i-1] == &hlComment {
				i--
			}
			if c := strings.TrimSpace(string(l.text[i:])); strings.HasPrefix(c, "#") {
				out = append(out, c)
			}
		}
	}
	return out
}
