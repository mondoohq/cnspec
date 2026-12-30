// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
)

// MQL's colors, as cnspec shell highlights it: keywords, resources, fields,
// strings, numbers, operators, brackets and comments.
var (
	hlKeyword  = lipgloss.NewStyle().Foreground(lipgloss.Color("204"))
	hlResource = lipgloss.NewStyle().Foreground(lipgloss.Color("39"))
	hlField    = lipgloss.NewStyle().Foreground(lipgloss.Color("156"))
	hlString   = lipgloss.NewStyle().Foreground(lipgloss.Color("221"))
	hlNumber   = lipgloss.NewStyle().Foreground(lipgloss.Color("141"))
	hlOperator = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	hlBracket  = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	hlComment  = lipgloss.NewStyle().Foreground(lipgloss.Color("242"))
)

var mqlKeywords = map[string]bool{
	"if": true, "else": true, "return": true, "where": true,
	"contains": true, "in": true, "not": true, "and": true, "or": true,
	"true": true, "false": true, "null": true, "props": true,
}

var mqlResources = map[string]bool{
	"asset": true, "mondoo": true, "users": true, "groups": true,
	"packages": true, "services": true, "processes": true, "ports": true,
	"files": true, "file": true, "command": true, "parse": true,
	"platform": true, "kernel": true, "sshd": true, "os": true,
	"aws": true, "gcp": true, "azure": true, "k8s": true, "terraform": true,
	"arista": true, "github": true, "gitlab": true, "okta": true, "ms365": true,
	"vsphere": true, "docker": true, "container": true, "image": true,
}

// mqlStyles is the style of each rune of src, nil for plain: the input
// draws rune by rune, around its cursor.
func mqlStyles(src string) []*lipgloss.Style {
	r := []rune(src)
	out := make([]*lipgloss.Style, len(r))
	paint := func(from, to int, s *lipgloss.Style) {
		for k := from; k < to && k < len(r); k++ {
			out[k] = s
		}
	}
	isWord := func(c rune) bool { return c == '_' || unicode.IsLetter(c) || unicode.IsDigit(c) }
	for i := 0; i < len(r); {
		c := r[i]
		switch {
		case c == '/' && i+1 < len(r) && r[i+1] == '/':
			end := i
			for end < len(r) && r[end] != '\n' {
				end++
			}
			paint(i, end, &hlComment)
			i = end
		case c == '"' || c == '\'':
			end := i + 1
			for end < len(r) && r[end] != c {
				if r[end] == '\\' {
					end++
				}
				end++
			}
			end = min(end+1, len(r))
			paint(i, end, &hlString)
			i = end
		case unicode.IsDigit(c):
			end := i
			for end < len(r) && (unicode.IsDigit(r[end]) || r[end] == '.') {
				end++
			}
			paint(i, end, &hlNumber)
			i = end
		case strings.ContainsRune("=!<>&|+-*/%~", c):
			n := 1
			if i+1 < len(r) && strings.Contains(" == != >= <= && || =~ !~ ", " "+string(r[i:i+2])+" ") {
				n = 2
			}
			paint(i, i+n, &hlOperator)
			i += n
		case strings.ContainsRune("(){}[]", c):
			paint(i, i+1, &hlBracket)
			i++
		case c == '_' || unicode.IsLetter(c):
			end := i
			for end < len(r) && isWord(r[end]) {
				end++
			}
			word := string(r[i:end])
			afterDot := i > 0 && r[i-1] == '.'
			switch {
			case mqlKeywords[word]:
				paint(i, end, &hlKeyword)
			case mqlResources[word] && !afterDot:
				paint(i, end, &hlResource)
			case afterDot || end < len(r) && r[end] == '.':
				paint(i, end, &hlField)
			}
			i = end
		default:
			i++
		}
	}
	return out
}

// highlightMQL colors MQL as cnspec shell does.
func highlightMQL(src string) string {
	styles := mqlStyles(src)
	var b strings.Builder
	for i, c := range []rune(src) {
		if styles[i] != nil {
			b.WriteString(styles[i].Render(string(c)))
		} else {
			b.WriteRune(c)
		}
	}
	return b.String()
}
