// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"slices"
	"strings"
	"unicode"

	"go.mondoo.com/cnspec/cli/launcher/forms"
)

// featured are the common places to start, in the order shown, with the
// title their card gets. Keep this the only list of them.
var featured = []struct{ name, title string }{
	{"local", "This computer"},
	{"container", "Container image"},
	{"k8s", "Kubernetes cluster"},
	{"aws", "AWS account"},
	{"azure", "Azure subscription"},
	{"gcp", "Google Cloud project"},
	{"terraform", "Terraform folder"},
	{"github", "GitHub"},
	{"ms365", "Microsoft 365"},
	{"ssh", "Remote host (SSH)"},
}

// titleOf is what cnspec calls a connector outside the catalog's
// grid: the title of its Featured card, else its product name.
func titleOf(c forms.Connector) string {
	if i := slices.IndexFunc(featured, func(f struct{ name, title string }) bool { return f.name == c.Name }); i >= 0 {
		return featured[i].title
	}
	return c.Title()
}

// entry is a connector as the catalog shows it.
type entry struct {
	forms.Connector
	title string
	// rank is its place in featured, or -1.
	rank int
}

// entryDesc is the line under an entry's category: the connector's
// description.
func entryDesc(e entry) string {
	return description(e.Connector)
}

func newEntries(catalog []forms.Connector) []entry {
	out := make([]entry, len(catalog))
	for i, c := range catalog {
		out[i] = entry{Connector: c, title: c.Title(), rank: slices.IndexFunc(featured, func(f struct{ name, title string }) bool { return f.name == c.Name })}
	}
	return out
}

// description is the connector's description as a sentence fragment
// starting with a capital letter.
func description(c forms.Connector) string {
	s := strings.TrimSpace(c.Short)
	if s == "" {
		return ""
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return strings.TrimSuffix(string(r), ".")
}

// glyph is the two-letter badge of a connector: the initials of a
// multi-word title, the capitals of a single word ("GitHub" → GH), or its
// first two letters.
func glyph(title string) string {
	words := strings.FieldsFunc(title, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(words) == 0 {
		return "··"
	}
	var out []rune
	if len(words) > 1 {
		out = []rune{[]rune(words[0])[0], []rune(words[1])[0]}
	} else {
		w := []rune(words[0])
		for i, r := range w {
			if i == 0 || unicode.IsUpper(r) && !unicode.IsUpper(w[i-1]) {
				out = append(out, r)
			}
		}
		if len(out) < 2 && len(w) > 1 {
			out = []rune{w[0], w[1]}
		}
	}
	if len(out) > 2 {
		out = out[:2]
	}
	return strings.ToUpper(string(out))
}
