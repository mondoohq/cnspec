// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	acp "github.com/coder/acp-go-sdk"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
)

// Slash commands: "/" at the start of the dock's prompt opens a menu over
// it with cnspec's own commands and, in a second group, the agent's (ACP
// available_commands_update). cnspec's commands run here and never reach
// the agent; choosing one of the agent's sends "/name args" as the prompt,
// as ACP specifies. An unknown command is not sent.

// slashCmd is a command in the menu.
type slashCmd struct {
	name, args, desc string
	agent            bool
	hint             bool // takes input: choosing it completes, Enter sends
	needsAgent       bool // about the conversation: hidden without an agent
}

// localCommands are cnspec's commands.
var localCommands = []slashCmd{
	{name: "scan", args: "[target]", desc: "scan the current target, or find a target to scan and open its form"},
	{name: "results", args: "[n|name]", desc: "the results of the last scan, or of scan n or a target in this session"},
	{name: "mql", args: "[query]", desc: "switch to MQL, or run one query"},
	{name: "connect", args: "[n|name|target]", desc: "the connection menu: switch the target, or connect another (a target's name opens its form)"},
	{name: "agent", args: "[name]", desc: "the agents: connect one, or switch"},
	{name: "new", args: "", desc: "start a new conversation", needsAgent: true},
	{name: "stop", args: "", desc: "stop the agent's answer, or the scan"},
	{name: "export", args: "json|yaml", desc: "write the results on screen to a file"},
	{name: "save", args: "[file]", desc: "review the policy the agent drafted and save it to a file", needsAgent: true},
	{name: "requirements", args: "[file]", desc: "what covers the requirements the agent works on; with a file, save it as CSV", needsAgent: true},
	{name: "disconnect", args: "[n|name]", desc: "close a connection: the current target, or one by number or name"},
	{name: "expand", args: "", desc: "expand the chat"},
	{name: "collapse", args: "", desc: "collapse the chat"},
	{name: "mode", args: "[auto|approve]", desc: "what the agent asks you for: auto (commands) or approve (network access too)", needsAgent: true},
	{name: "permissions", args: "", desc: "what MQL may not use, and what waits for approval"},
	{name: "help", args: "[mql|resource]", desc: "all commands and keys; MQL resources, or a resource's fields and methods"},
	{name: "clear", args: "", desc: "clear the chat (ctrl+l); the agent keeps the conversation"},
	{name: "quit", args: "", desc: "quit cnspec"},
}

// unknownCommand is the note for a command nobody knows.
const unknownCommand = "unknown command, /help lists them"

func isLocal(name string) bool {
	return slices.ContainsFunc(localCommands, func(c slashCmd) bool { return c.name == name })
}

// agentCommands are the agent's own commands, without those cnspec's
// shadow.
func (a *agentUI) agentCommands() []slashCmd {
	var out []slashCmd
	for _, c := range a.commands {
		if c.Name == "" || isLocal(c.Name) {
			continue
		}
		sc := slashCmd{name: c.Name, desc: oneLine(c.Description), agent: true}
		if c.Input != nil && c.Input.Unstructured != nil {
			sc.args, sc.hint = c.Input.Unstructured.Hint, true
		}
		out = append(out, sc)
	}
	return out
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if i := strings.Index(s, ". "); i > 0 {
		s = s[:i]
	}
	return s
}

// slashQuery is the command name typed so far, while the menu applies.
func (a *agentUI) slashQuery() (string, bool) {
	if !strings.HasPrefix(a.input, "/") || strings.ContainsAny(a.input, " ") {
		return "", false
	}
	return a.input[1:], true
}

// menuOpen tells whether the slash menu shows.
func (m *model) menuOpen() bool {
	a := m.agent
	if !m.dockFocus || a.menuClosed || a.asking() != nil {
		return false
	}
	_, ok := a.slashQuery()
	return ok
}

// menuItems are the commands matching what was typed: names that start
// with it first, then names that contain it; cnspec's, then the agent's.
func (a *agentUI) menuItems() []slashCmd {
	q, _ := a.slashQuery()
	q = strings.ToLower(q)
	pick := func(cmds []slashCmd) []slashCmd {
		var pre, in []slashCmd
		for _, c := range cmds {
			n := strings.ToLower(c.name)
			switch {
			case strings.HasPrefix(n, q):
				pre = append(pre, c)
			case strings.Contains(n, q):
				in = append(in, c)
			}
		}
		return append(pre, in...)
	}
	local := localCommands
	if a.none() {
		local = slices.DeleteFunc(slices.Clone(local), func(c slashCmd) bool { return c.needsAgent })
	}
	return append(pick(local), pick(a.agentCommands())...)
}

// menuRow is a line of the menu: a group label or a command.
type menuRow struct {
	label string
	item  int // index into the items, or -1
}

// menuRows lays out the items with the agent's group label.
func (a *agentUI) menuRows(items []slashCmd) []menuRow {
	var rows []menuRow
	q, _ := a.slashQuery()
	labeled := false
	for i, c := range items {
		if c.agent && !labeled {
			rows = append(rows, menuRow{label: "the agent's · " + agentLabel(a.current()), item: -1})
			labeled = true
		}
		rows = append(rows, menuRow{item: i})
	}
	switch {
	case len(items) == 0:
		rows = append(rows, menuRow{label: unknownCommand, item: -1})
	case !labeled && q == "" && a.session == nil && !a.none():
		rows = append(rows, menuRow{label: "the agent's commands show once it has started", item: -1})
	}
	return rows
}

// menuHeight is the most rows the menu takes on a w×h screen.
func menuHeight(w, h int) int {
	if small(w, h) && !tall(w, h) {
		return max(min(5, h/4), 2)
	}
	return max(min(10, h/4), 3)
}

// menuView draws the menu in at most rows lines; hits are relative to its
// first line.
func (m *model) menuView(w, rows int) ([]string, []hit) {
	a := m.agent
	items := a.menuItems()
	a.menuSel = min(max(a.menuSel, 0), max(len(items)-1, 0))
	all := a.menuRows(items)
	sel := slices.IndexFunc(all, func(r menuRow) bool { return r.item == a.menuSel && r.item >= 0 })
	top := 0
	if len(all) > rows {
		top = min(max(sel-rows+1, 0), len(all)-rows)
		if sel > 0 && all[sel-1].item < 0 && sel-1 < top {
			top = sel - 1 // keep the group's label with its first command
		}
	}
	nameW := 0
	for _, c := range items {
		nameW = max(nameW, ansi.StringWidth("/"+c.name+" "+c.args))
	}
	nameW = min(nameW, w/2)
	var lines []string
	var hits []hit
	for i := top; i < min(top+rows, len(all)); i++ {
		r := all[i]
		if r.item < 0 {
			lines = append(lines, styleDim.Render(ansi.Truncate(" "+r.label, w, "…")))
			continue
		}
		c := items[r.item]
		name := "/" + c.name
		if c.args != "" {
			name += " " + c.args
		}
		name = ansi.Truncate(name, nameW, "…")
		name += strings.Repeat(" ", nameW-ansi.StringWidth(name))
		desc := ansi.Truncate(c.desc, max(w-nameW-4, 0), "…")
		line := " " + name + "  "
		if r.item == a.menuSel {
			line = styleSelect.Render(line) + styleStrong.Render(desc)
		} else {
			line = styleKey.Render(line) + styleDim.Render(desc)
		}
		lines = append(lines, ansi.Truncate(line, w, ""))
		hits = append(hits, hit{len(lines) - 1, 0, w, "menu:" + strconv.Itoa(r.item)})
	}
	if len(all) > rows { // there is more: say so on the last line
		mark := "↕"
		last := ansi.Truncate(lines[len(lines)-1], w-2, "")
		lines[len(lines)-1] = last + strings.Repeat(" ", max(w-2-ansi.StringWidth(last), 0)) + styleDim.Render(mark+" ")
	}
	return lines, hits
}

// menuKey handles a key while the menu is open; it reports whether it used
// it.
func (m *model) menuKey(k tea.KeyMsg) (tea.Cmd, bool) {
	a := m.agent
	items := a.menuItems()
	switch k.String() {
	case "up":
		a.menuSel = max(a.menuSel-1, 0)
	case "down":
		a.menuSel = min(a.menuSel+1, max(len(items)-1, 0))
	case "tab":
		if a.menuSel < len(items) {
			a.input = "/" + items[a.menuSel].name + " "
		}
	case "enter":
		if a.menuSel < len(items) {
			return m.choose(items[a.menuSel]), true
		}
		return m.send(), true
	default:
		return nil, false
	}
	return nil, true
}

// choose runs a command from the menu; one that takes input is completed
// instead, for the user to type it.
func (m *model) choose(c slashCmd) tea.Cmd {
	if c.hint {
		m.agent.input = "/" + c.name + " "
		return nil
	}
	if c.agent { // as it is: never read again as one of cnspec's
		m.agent.input, m.agent.menuSel, m.agent.menuClosed = "", 0, false
		return m.agentCommand("/" + c.name)
	}
	m.agent.input = "/" + c.name
	return m.send()
}

// slash runs a typed command line ("/name args").
func (m *model) slash(text string) tea.Cmd {
	a := m.agent
	name, args, _ := strings.Cut(strings.TrimPrefix(text, "/"), " ")
	args = strings.TrimSpace(args)
	a.input, a.menuSel, a.menuClosed = "", 0, false
	if isLocal(name) {
		return m.runLocal(name, args)
	}
	if slices.ContainsFunc(a.agentCommands(), func(c slashCmd) bool { return c.name == name }) {
		return m.agentCommand(text)
	}
	m.note(unknownCommand)
	a.expanded = a.expanded || !small(m.frameSize())
	return nil
}

// agentCommand sends one of the agent's commands, as typed.
func (m *model) agentCommand(text string) tea.Cmd {
	a := m.agent
	if a.busy {
		a.input = text // wait for the turn to end
		return nil
	}
	a.expanded, m.dockFocus = true, true
	a.entries = append(a.entries, chatEntry{kind: chatUser, text: text})
	return a.ask(strings.TrimSpace(text))
}

// runLocal runs one of cnspec's commands.
func (m *model) runLocal(name, args string) tea.Cmd {
	a := m.agent
	leave := func() { a.expanded, m.dockFocus = false, false } // for the screen
	if cmd, ok := m.runCLICommand(name, args); ok {
		return cmd
	}
	switch name {
	case "scan":
		leave()
		if args == "" {
			if c := m.shell.active; c != nil {
				return m.scanConn(c) // the chip's target
			}
			return m.openPicker()
		}
		m.openPicker()
		s := m.start
		for _, e := range s.entries {
			if strings.EqualFold(e.Name, args) || strings.EqualFold(e.title, args) {
				return openEntry(e, false)
			}
		}
		s.query = args
		s.refresh()
		if len(s.shown) == 1 {
			return openEntry(s.entries[s.shown[0]], false)
		}
	case "results":
		return m.resultsCommand(args)
	case "mql":
		if args != "" {
			a.mql, a.expanded, m.dockFocus = true, true, true
			return m.query(pendingQuery{src: args})
		}
		a.mql = !a.mql
	case "connect":
		if args != "" {
			c := m.findConn(args)
			if _, err := strconv.Atoi(args); c == nil && err == nil {
				m.note(fmt.Sprintf("no connection %q; open ones: %s", args, m.connList()))
				return nil
			}
			if c == nil {
				// Not an open connection: a target to connect. The catalog
				// opens on it, and its form when the words name one target.
				leave()
				m.openPickerToConnect()
				s := m.start
				for _, e := range s.entries {
					if strings.EqualFold(e.Name, args) || strings.EqualFold(e.title, args) {
						return openEntry(e, true)
					}
				}
				s.query = args
				s.refresh()
				if len(s.shown) == 1 {
					return openEntry(s.entries[s.shown[0]], true)
				}
				return nil
			}
			m.note("the target is " + c.name())
			return m.openTarget(c)
		}
		leave()
		return m.openConnMenu()
	case "agent":
		if args == "" {
			return m.openAgents()
		}
		return m.switchAgent(args)
	case "new":
		if a.none() {
			return m.openAgents()
		}
		a.reset()
	case "stop":
		switch {
		case a.busy && a.session != nil:
			a.session.Cancel()
		case a.stopStart():
		case m.scanning():
			m.scan.cancel()
		default:
			m.note("nothing runs")
		}
	case "export":
		format := strings.ToLower(strings.TrimSpace(args))
		if format == "" {
			format = "json"
		}
		if format != "json" && format != "yaml" {
			m.note("/export writes json or yaml")
			return nil
		}
		return func() tea.Msg { return exportMsg{format} }
	case "save":
		a.expanded, m.dockFocus = true, true
		return m.reviewDrafts(args)
	case "requirements":
		m.requirementsCommand(args)
	case "disconnect":
		return m.disconnectCommand(args)
	case "expand":
		a.expanded, m.dockFocus = true, true
	case "collapse":
		a.expanded = false
	case "mode":
		if args == "" {
			m.note(modeText(m.mode()) + "\n/mode auto or /mode approve switches")
			break
		}
		mode, err := mqlshell.ParseMode(args)
		if err != nil {
			m.note(err.Error())
			break
		}
		m.setMode(mode)
	case "permissions":
		a.expanded = true
		m.note(permissionsText(m.mode(), mqlshell.UserRule()))
	case "help":
		a.expanded = true
		if args != "" {
			m.mqlHelp(args)
			break
		}
		m.note(helpText(a.none()))
	case "clear":
		m.clearChat()
	case "quit":
		return m.quit()
	}
	return nil
}

// switchAgent switches to the named agent, which starts a new
// conversation; without a name it lists them.
func (m *model) switchAgent(name string) tea.Cmd {
	a := m.agent
	a.expanded = true
	if name == "" {
		var b strings.Builder
		b.WriteString("agents found:")
		for i, f := range a.found {
			mark := "  "
			if f.Name == a.current().Name && (a.session != nil || i == a.pick) {
				mark = "› "
			}
			b.WriteString("\n" + mark + f.Name + " (/agent " + strings.ToLower(f.ID) + ")")
		}
		m.note(b.String())
		return nil
	}
	name, model, _ := strings.Cut(strings.TrimSpace(name), " ")
	model = strings.TrimSpace(model)
	n := strings.ToLower(name)
	i := slices.IndexFunc(a.found, func(f agent.Found) bool {
		return strings.ToLower(f.ID) == n || strings.HasPrefix(strings.ToLower(f.Name), n)
	})
	if i < 0 {
		m.note(fmt.Sprintf("no agent %q; /agent lists them", name))
		return nil
	}
	f := a.found[i]
	if model != "" {
		if f.LLM == nil {
			m.note(f.Name + " picks its model itself")
			return nil
		}
		if err := f.LLM.SetModel(model); err != nil {
			m.note(err.Error())
			return nil
		}
	} else if a.current().ID == f.ID {
		m.note("already asking " + f.Name)
		return nil
	}
	a.reset()
	a.pick = i
	what := a.current().Name
	switch {
	case f.LLM != nil:
		what += " · " + f.LLM.Model
	case f.Model != "":
		what += " · " + f.Model // the model of the agent's own settings
	}
	m.note("now using " + what)
	return nil
}

// reset ends the conversation: the session closes and the dock clears; the
// next prompt starts a new one.
func (a *agentUI) reset() {
	a.stopStart()
	a.starts++ // the session of a start in progress is closed when it comes
	a.cancel = nil
	if a.session != nil {
		if a.busy {
			a.session.Cancel()
		}
		_ = a.session.Close()
	}
	a.session, a.busy, a.starting, a.pending, a.dropAll = nil, false, false, "", true
	a.base += len(a.entries) // an old query's line never matches a new one
	a.entries, a.queued, a.commands, a.offers, a.sized = nil, nil, nil, nil, 0
	a.finding, a.noted, a.scroll = nil, false, 0
	a.readable = nil
	a.host.list.Clear()
	a.drafts = draftState{round: a.drafts.round + 1}
}

// permissionsText is what /permissions shows.
func permissionsText(mode mqlshell.Mode, user mqlshell.Rule) string {
	lines := []string{"the agent's queries that use " + strings.Join(mqlshell.Approval, ", ") + " run commands: each waits for your approval"}
	network := "the agent's queries that use " + strings.Join(mqlshell.Network, ", ") + " contact the network: "
	if mode == mqlshell.ModeApprove {
		lines = append(lines, network+"each waits for your approval (approve mode)")
	} else {
		lines = append(lines, network+"they run without asking (auto mode; /mode approve asks)")
	}
	p := user.Permissions
	src := user.Source
	if src == "" {
		src = "in your config"
	}
	if len(p.Deny) > 0 {
		lines = append(lines, "permissions.deny "+src+": "+strings.Join(p.Deny, ", ")+" (your queries and the agent's)")
	} else {
		lines = append(lines, "no permissions.deny in mondoo.yml; your own queries may use every resource")
	}
	if len(p.Allow) > 0 {
		lines = append(lines, "permissions.allow "+src+": "+strings.Join(p.Allow, ", ")+" (not supported yet: every query fails)")
	}
	return strings.Join(lines, "\n")
}

// helpText is what /help shows; without an agent, the commands about the
// conversation are marked.
func helpText(noAgent bool) string {
	var b strings.Builder
	b.WriteString("commands (cnspec runs these; the agent never sees them):")
	for _, c := range localCommands {
		name := "/" + c.name
		if c.args != "" {
			name += " " + c.args
		}
		desc := c.desc
		if c.needsAgent && noAgent {
			desc += " (with an agent)"
		}
		b.WriteString("\n  " + name + " · " + desc)
	}
	b.WriteString("\n  /help <resource> · MQL resources and fields, e.g. /help packages; /help mql lists them all")
	if noAgent {
		b.WriteString("\nto ask cnspec, connect a coding agent: /agent shows how.")
	} else {
		b.WriteString("\nan agent's own commands are listed under its name in the / menu.")
	}
	return b.String() + "\n" + keysHelp(noAgent)
}

// commandName is what an agent's command may be called: no spaces, quotes
// or MQL, so "/name" can never read as one of cnspec's commands with
// arguments.
var commandName = regexp.MustCompile(`^[a-z0-9:_-]+$`)

// setCommands takes the agent's commands from a session update, without
// names that do not fit commandName.
func (a *agentUI) setCommands(cmds []acp.AvailableCommand) {
	a.commands = nil
	for _, c := range cmds {
		if !commandName.MatchString(c.Name) {
			continue
		}
		c.Description = clean(c.Description)
		if c.Input != nil && c.Input.Unstructured != nil {
			hint := *c.Input.Unstructured
			hint.Hint = clean(hint.Hint)
			c.Input = &acp.AvailableCommandInput{Unstructured: &hint}
		}
		a.commands = append(a.commands, c)
	}
}

// connectorSelected tells whether the catalog has a connector selected.
func (m *model) connectorSelected() bool {
	_, ok := m.start.selected()
	return ok
}
