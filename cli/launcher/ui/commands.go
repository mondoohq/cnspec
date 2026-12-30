// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/forms"
)

// cnspec's CLI in the dock: runs of other modes (/vuln, /sbom, /aibom,
// /discover), what would run (/policies, /frameworks), the providers
// (/providers, which installs or updates after a tap to confirm), /status,
// /version, and the sign-in (/login, /logout). They are the user's: no
// agent tool signs in or out, installs providers or changes the config.

// cliCommands are the commands this file adds to the menu.
var cliCommands = []slashCmd{
	{name: "vuln", args: "[target]", desc: "look for vulnerabilities; this computer by default"},
	{name: "sbom", args: "[target]", desc: "list the software (SBOM)"},
	{name: "aibom", args: "[target]", desc: "list AI models and services (AIBOM)"},
	{name: "discover", args: "[target]", desc: "list the assets a target has"},
	{name: "policies", args: "", desc: "the policies a scan would run"},
	{name: "frameworks", args: "", desc: "compliance frameworks"},
	{name: "providers", args: "[install|update name]", desc: "installed providers; install or update one"},
	{name: "status", args: "", desc: "cnspec's status and sign-in"},
	{name: "version", args: "", desc: "cnspec's version"},
	{name: "login", args: "", desc: "sign in to Mondoo Platform"},
	{name: "logout", args: "", desc: "sign out of Mondoo Platform"},
}

func init() {
	// before /help and /quit, which close the menu
	i := slices.IndexFunc(localCommands, func(c slashCmd) bool { return c.name == "permissions" })
	localCommands = slices.Insert(localCommands, i, cliCommands...)
}

// cliDoneMsg is a cnspec command run for the dock, with what it printed.
type cliDoneMsg struct {
	title string
	out   string
	err   error
	after func(*model) // e.g. a sign-in refreshes what depends on it
}

// policiesMsg answers /policies.
type policiesMsg struct {
	refs []agent.PolicyRef
	err  error
}

// cliTail is how much a command's output the dock shows.
const cliTail = 30

// noteMsg is a note for the conversation, from work done off the UI
// goroutine.
type noteMsg string

// runCLI runs this binary with args, without a shell, and reports what it
// printed. env adds to the environment, e.g. a token, never to argv.
var runCLI = func(title string, args, env []string) tea.Cmd {
	return func() tea.Msg {
		self, err := os.Executable()
		if err != nil {
			self = os.Args[0]
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, self, args...)
		cmd.Env = append(append(os.Environ(), env...), "MONDOO_AUTO_UPDATE=false")
		cmd.WaitDelay = 5 * time.Second // a child that holds the pipes open
		out := &runOutput{}
		cmd.Stdout, cmd.Stderr = out, out
		err = cmd.Run()
		return cliDoneMsg{title: title, out: out.String(), err: err}
	}
}

// cliDone shows a command's output in the dock, its tail and scrubbed.
func (m *model) cliDone(msg cliDoneMsg) tea.Cmd {
	lines := strings.Split(strings.TrimSpace(ansi.Strip(msg.out)), "\n")
	if len(lines) > cliTail {
		lines = append([]string{fmt.Sprintf("… %d lines before", len(lines)-cliTail)}, lines[len(lines)-cliTail:]...)
	}
	text := scrubLines(strings.Join(lines, "\n"))
	head := msg.title
	if msg.err != nil {
		head += " did not work"
	}
	if strings.TrimSpace(text) != "" {
		head += ":\n" + text
	}
	m.note(head)
	if msg.after != nil {
		msg.after(m)
	}
	a := m.agent
	a.expanded, a.scroll = a.expanded || !small(m.frameSize()), 0
	return nil
}

// scrubLines hides what looks like a secret in each line; a line cut for
// length keeps its "…".
func scrubLines(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = scrub(l)
	}
	return strings.Join(lines, "\n")
}

// runCLICommand handles the commands of this file; ok is false for others.
func (m *model) runCLICommand(name, args string) (tea.Cmd, bool) {
	a := m.agent
	show := func() { a.expanded, m.dockFocus = a.expanded || !small(m.frameSize()), true }
	switch name {
	case "vuln", "sbom", "aibom", "discover":
		return m.modeCommand(name, args), true
	case "policies":
		show()
		m.note("looking up the policies…")
		h := a.host
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			refs, err := h.Policies(ctx)
			return policiesMsg{refs, err}
		}, true
	case "frameworks":
		show()
		var names []string
		for _, s := range slices.Backward(m.scans) {
			if s.Report != nil && s.Report.Bundle != nil {
				for _, f := range s.Report.Bundle.Frameworks {
					if !slices.Contains(names, f.Name) {
						names = append(names, f.Name)
					}
				}
			}
		}
		if len(names) > 0 {
			m.note("frameworks in this session's scans:\n  " + strings.Join(names, "\n  "))
		}
		if _, err := a.host.Frameworks(context.Background()); err != nil {
			m.note(err.Error())
		}
		return nil, true
	case "providers":
		show()
		return m.providersCommand(args), true
	case "status":
		show()
		return runCLI("cnspec status", []string{"status"}, nil), true
	case "version":
		show()
		return func() tea.Msg { // reads the config and the providers
			ab := about()
			text := "cnspec " + ab.Version
			if ab.SignedIn {
				text += " · signed in to " + ab.Space
			} else {
				text += " · not signed in"
			}
			return noteMsg(fmt.Sprintf("%s · %d providers (/providers lists them)", text, len(ab.Providers)))
		}, true
	case "login":
		return m.openLogin(), true
	case "logout":
		show()
		if !signedIn() {
			m.note("cnspec is not signed in")
			return nil, true
		}
		m.confirm("Sign out of Mondoo Platform?", "Sign out", runCLI("cnspec logout", []string{"logout", "--force"}, nil))
		return nil, true
	}
	return nil, false
}

// modeCommand opens a form that runs mode on a target: the one named, the
// connector selected in the catalog, or the active connection.
func (m *model) modeCommand(mode, args string) tea.Cmd {
	var conn forms.Connector
	var values map[string]string
	switch {
	case args != "":
		i := slices.IndexFunc(m.start.entries, func(e entry) bool {
			return (strings.EqualFold(e.Name, args) || strings.EqualFold(e.title, args))
		})
		if i < 0 {
			m.note(fmt.Sprintf("no target %q; /scan %s searches for it", args, args))
			return nil
		}
		conn = m.start.entries[i].Connector
	case m.screen == screenPicker && m.connectorSelected():
		e, _ := m.start.selected()
		conn = e.Connector
	case m.shell.active != nil:
		conn, values = m.shell.active.cmd.conn, m.shell.active.cmd.values
	default:
		m.note("pick a target first: /" + mode + " ssh, for example")
		return nil
	}
	if !m.supports(mode, conn.Name) {
		m.note(fmt.Sprintf("%s does not run on %s; it runs on %s", mode, titleOf(conn), m.modeConnectors(mode)))
		m.agent.expanded = m.agent.expanded || !small(m.frameSize())
		return nil
	}
	m.agent.expanded, m.dockFocus = false, false
	return func() tea.Msg { return openFormMsg{conn: conn, values: values, mode: mode} }
}

// policiesDone shows what /policies found.
func (m *model) policiesDone(msg policiesMsg) {
	var lines []string
	for _, s := range slices.Backward(m.scans) {
		if s.Report == nil || s.Report.Bundle == nil {
			continue
		}
		for _, p := range s.Report.Bundle.Policies {
			if l := "  " + p.Name + " · ran in scan " + fmt.Sprint(s.ID); !slices.Contains(lines, l) {
				lines = append(lines, l)
			}
		}
	}
	if msg.err != nil && len(lines) == 0 {
		m.note(msg.err.Error())
		return
	}
	target := "this computer"
	if c := m.shell.active; c != nil {
		target = c.name()
	}
	if len(msg.refs) > 0 {
		lines = append(lines, fmt.Sprintf("a scan of %s runs (%s):", target, msg.refs[0].Source))
		for _, r := range msg.refs {
			lines = append(lines, "  "+r.UID)
		}
	}
	m.note("policies:\n" + strings.Join(lines, "\n"))
}

// providersCommand lists the providers, or asks to install or update one.
func (m *model) providersCommand(args string) tea.Cmd {
	verb, name, _ := strings.Cut(args, " ")
	name = strings.TrimSpace(name)
	switch verb {
	case "":
		return func() tea.Msg { // reads the providers' directory
			var lines []string
			for _, p := range installedProviders() {
				lines = append(lines, fmt.Sprintf("  %s %s", p.Name, p.Version))
			}
			return noteMsg("installed providers:\n" + strings.Join(lines, "\n") + "\n/providers install name or /providers update [name] changes them")
		}
	case "install":
		if name == "" || strings.ContainsAny(name, " /\\") || strings.HasPrefix(name, "-") {
			m.note("which provider? /providers install name")
			return nil
		}
		m.confirm("Install the "+name+" provider?", "Install", runCLI("cnspec providers install "+name, []string{"providers", "install", name}, nil))
	case "update":
		if strings.HasPrefix(name, "-") || strings.ContainsAny(name, " /\\") {
			m.note("which provider? /providers update [name]")
			return nil
		}
		what, argv := "all providers", []string{"providers", "update"}
		if name != "" {
			what, argv = "the "+name+" provider", append(argv, name)
		}
		m.confirm("Update "+what+"?", "Update", runCLI("cnspec "+strings.Join(argv, " "), argv, nil))
	default:
		m.note("/providers, /providers install name or /providers update [name]")
	}
	return nil
}
