// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package mqlshell

import (
	"slices"
	"strings"
	"unicode"

	"go.mondoo.com/mql/mqlc"
)

// Suggestion completes partial MQL: the name to put in, and what it is.
type Suggestion struct {
	Text        string `json:"text"`
	Description string `json:"description,omitempty"`
}

// maxSuggestions caps what one completion returns.
const maxSuggestions = 50

// CompleteWith completes partial MQL with conf: the compiler's own
// suggestions for the name being typed, as `cnspec shell` and `cnspec lsp`
// show them. Two cases the compiler leaves out are filled in: inside the
// argument of a list function (users.where(sh) the names are the list
// element's fields, as in a block; and right after a { or ( every field
// is a suggestion.
func CompleteWith(conf mqlc.CompilerConfig, text string) []Suggestion {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	src := scopeArgs(text)
	out := suggest(conf, src)
	if len(out) == 0 && partialWord(src) == "" && strings.ContainsAny(lastChar(src), "{(") {
		// nothing typed yet in a block: the fields, from every first letter
		seen := map[string]bool{}
		for c := 'a'; c <= 'z'; c++ {
			for _, s := range suggest(conf, src+string(c)) {
				if !seen[s.Text] {
					seen[s.Text] = true
					out = append(out, s)
				}
			}
		}
		slices.SortFunc(out, func(a, b Suggestion) int { return strings.Compare(a.Text, b.Text) })
	}
	if len(out) > maxSuggestions {
		out = out[:maxSuggestions]
	}
	return out
}

func suggest(conf mqlc.CompilerConfig, src string) []Suggestion {
	bundle, _ := mqlc.Compile(src, nil, conf)
	if bundle == nil {
		return nil
	}
	var out []Suggestion
	for _, s := range bundle.Suggestions {
		out = append(out, Suggestion{Text: s.Field, Description: s.Title})
	}
	return out
}

// PartialWord is the name being typed at the end of text: what a
// suggestion replaces.
func PartialWord(text string) string { return partialWord(text) }

func partialWord(text string) string {
	r := []rune(text)
	i := len(r)
	for i > 0 && (unicode.IsLetter(r[i-1]) || unicode.IsDigit(r[i-1]) || r[i-1] == '_') {
		i--
	}
	return string(r[i:])
}

func lastChar(s string) string {
	s = strings.TrimRightFunc(s, unicode.IsSpace)
	if s == "" {
		return ""
	}
	return s[len(s)-1:]
}

// listFuncs take a function of the list's element: in their argument the
// element's fields are in scope.
var listFuncs = []string{"where", "all", "any", "none", "one", "contains", "map", "having", "first", "last"}

// scopeArgs rewrites the open arguments of list functions as blocks, so
// the compiler suggests the element's fields: users.where(sh → users { sh.
func scopeArgs(text string) string {
	var open []int // unmatched ( outside strings, by byte
	var quote byte
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case quote != 0:
			switch c {
			case '\\':
				i++
			case quote:
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(':
			open = append(open, i)
		case c == ')' && len(open) > 0:
			open = open[:len(open)-1]
		}
	}
	for j := len(open) - 1; j >= 0; j-- {
		p := open[j]
		k := p
		for k > 0 && (unicode.IsLetter(rune(text[k-1])) || text[k-1] == '_') {
			k--
		}
		if k == 0 || text[k-1] != '.' || !slices.Contains(listFuncs, text[k:p]) {
			continue
		}
		text = text[:k-1] + " { " + text[p+1:]
	}
	return text
}
