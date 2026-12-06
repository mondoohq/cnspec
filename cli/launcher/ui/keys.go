// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import "strings"

// binding is a key, what it does and where. bindings are cnspec's keys:
// /help lists them from here, and the key tests press each one on every
// screen it names, so the help cannot drift from what the keys do.
type binding struct {
	key, does string
	where     []screen // nil: everywhere
	agent     bool     // only with a coding agent
}

var bindings = []binding{
	{key: "ctrl+k", does: "opens the connection menu: the target's details, switch, connect another, scan, MQL, disconnect (or tap the target at the top right of home, or /connect)"},
	{key: "/", does: "opens the commands"},
	{key: "esc", does: "goes back one level"},
	{key: "ctrl+c", does: "stops what runs (the agent's answer, a scan on screen), else clears the input, else a second ctrl+c within 2s quits; it asks first when something would be lost"},
	{key: "esc", does: "in the input, stops the agent's answer"},
	{key: "tab", does: "moves between the panes and the chat"},
	{key: "ctrl+e", does: "expands or collapses the chat on the screens over home"},
	{key: "ctrl+o", does: "opens what the agent offers, or a scan that finished"},
	{key: "ctrl+t", does: "switches the chat between asking and MQL", agent: true},
	{key: "shift+tab", does: "switches the chat between asking and MQL", agent: true, where: []screen{screenHome}},
	{key: "←→", does: "with nothing typed, choose a quick action; enter runs it, esc returns to the input", where: []screen{screenHome}},
	{key: ">query", does: "in the chat, runs MQL once", agent: true},
	{key: "ctrl+r", does: "goes to the running scan or the last results, while the input is empty", where: []screen{screenHome}},
	{key: "ctrl+←/→", does: "moves the border between the panes side by side (or drag it; a double-click resets it)", where: []screen{screenPicker}},
	{key: "ctrl+↑/↓", does: "makes the chat taller or shorter on the screens over home (or drag its top border)", where: []screen{screenScan, screenOutput}},
	{key: "←→ ↑↓", does: "in the chat input, move the cursor; ↑↓ on the first or last line bring back what was sent"},
	{key: "alt+enter", does: "in the chat input, adds a line (or ctrl+j); in MQL, enter on an open block does too"},
	{key: "ctrl+r", does: "in the chat input, with text typed, finds what was sent with it; again for older"},
	{key: "ctrl+l", does: "clears the chat (or /clear)"},
	{key: "alt+↑↓", does: "select a step in the chat (a query, a scan, the agent's tools); enter opens its details, esc unselects"},
	{key: "details", does: "in the details pane, once it has the focus (tab, or a tap in it; the input then shows no cursor): ↑↓ move, / filter, v raw, s sort, enter folds, c copies the MQL, r runs it again, a asks about it, esc closes. While the input has the focus, every letter types"},
	{key: "results", does: "a scan's details (Details › on its step, Results ›, /results, ctrl+r): its checks, the worst first; the title is a breadcrumb (target › Findings › check), a tap on a crumb or esc/backspace goes up a level; ↑ at the top goes to the filter row: the Policy, State and Severity dropdowns and Export ▾ (←→ move, space opens one; in it ↑↓ and space, esc closes); / filters by text, g groups by policy, e exports, enter opens a check: its MQL first (c or Copy copies it), then the result and description; r scans again, a asks about the scan or the open check"},
	{key: "?", does: "on an empty chat input, opens /help"},
	{key: "tab", does: "in MQL, puts in the selected completion"},
}

// keysHelp is the keys part of /help.
func keysHelp(noAgent bool) string {
	var b strings.Builder
	b.WriteString("keys:")
	for _, k := range bindings {
		if k.agent && noAgent {
			continue
		}
		b.WriteString("\n  " + k.key + " · " + k.does)
		if len(k.where) > 0 {
			var names []string
			for _, s := range k.where {
				names = append(names, screenNames[s])
			}
			b.WriteString(" (" + strings.Join(names, ", ") + ")")
		}
	}
	return b.String()
}

// screenNames are the screens as /help names them.
var screenNames = map[screen]string{
	screenHome: "home", screenPicker: "connect a target", screenForm: "a form", screenScan: "a scan",
	screenConn: "the connection menu", screenAgents: "agents", screenOutput: "a run's output", screenLogin: "sign-in",
}
