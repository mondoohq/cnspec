// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"strings"

	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
)

// /help mql and /help <resource> are cnspec shell's help and help
// <resource>: the resources, or a resource's fields and methods with their
// descriptions, from the connected target's schema, or the installed
// providers' without a connection. They need no agent.

// helpSchema is the schema help reads: the target's, else the providers'.
func (m *model) helpSchema() resources.ResourcesSchema {
	if c := m.shell.active; c != nil && c.session != nil {
		return c.session.Schema()
	}
	return providers.Coordinator.Schema()
}

// mqlHelp puts the help for arg in the chat, under its line.
func (m *model) mqlHelp(arg string) {
	a := m.agent
	schema := m.helpSchema()
	a.entries = append(a.entries, chatEntry{kind: chatMQL, text: "/help " + arg})
	var lines []string
	label := func(e mqlshell.HelpEntry) string {
		if e.Label != "" {
			return " [" + e.Label + "]"
		}
		return ""
	}
	switch strings.ToLower(arg) {
	case "mql", "resources":
		for _, r := range mqlshell.Resources(schema) {
			lines = append(lines, withTitle(r.Name+label(r), r.Title))
		}
	default:
		h, ok := mqlshell.Resource(schema, arg)
		if !ok {
			a.entries = append(a.entries, chatEntry{kind: chatError,
				text: fmt.Sprintf("no resource %q: /help mql lists them", arg)})
			return
		}
		head := withTitle(h.Name+label(mqlshell.HelpEntry{Label: h.Label}), h.Title)
		if h.ListOf != "" {
			head += " (a list of " + h.ListOf + ")"
		}
		lines = append(lines, head)
		if len(h.Fields) > 0 {
			lines = append(lines, "fields:")
			for _, f := range h.Fields {
				lines = append(lines, withTitle("  "+f.Name+label(f)+" "+f.Type, f.Title))
			}
		}
		if len(h.Methods) > 0 {
			lines = append(lines, "methods:")
			for _, f := range h.Methods {
				lines = append(lines, withTitle("  "+f.Name, f.Title))
			}
		}
	}
	a.entries = append(a.entries, chatEntry{kind: chatResult, text: strings.Join(lines, "\n")})
}

// helpComplete completes what follows /help: resource names, or after a
// dot the fields of the resource before it.
func (m *model) helpComplete(arg string) []mqlshell.Suggestion {
	if strings.ContainsAny(arg, " ") {
		return nil
	}
	schema := m.helpSchema()
	var out []mqlshell.Suggestion
	if i := strings.LastIndex(arg, "."); i >= 0 {
		h, ok := mqlshell.Resource(schema, arg[:i])
		if !ok {
			return nil
		}
		for _, f := range h.Fields {
			if strings.HasPrefix(f.Name, arg[i+1:]) {
				out = append(out, mqlshell.Suggestion{Text: f.Name, Description: f.Title})
			}
		}
		return out
	}
	for _, r := range append([]mqlshell.HelpEntry{{Name: "mql", Title: "all resources"}}, mqlshell.Resources(schema)...) {
		if strings.HasPrefix(r.Name, arg) {
			out = append(out, mqlshell.Suggestion{Text: r.Name, Description: r.Title})
		}
	}
	return out
}

// withTitle is "name: title", or the name without a title.
func withTitle(name, title string) string {
	if title == "" {
		return name
	}
	return name + ": " + title
}
