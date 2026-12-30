// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What cnspec shell does, in the dock's MQL mode (KEYS.md, "cnspec shell
// → cnspec agent").

// shellModel is completeModel with what ran.
func shellModel(t *testing.T) (*model, *[]string) {
	m, _ := agentModel(t)
	ran := fakeShell(t, m)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	connectWith(t, m, "local", nil)
	m.screen = screenHome
	m.agent.mql, m.agent.expanded, m.dockFocus = true, false, true
	return m, ran
}

func enter(m *model) {
	_, cmd := m.Update(key("enter"))
	drive(m, cmd)
}

// help, clear, exit and quit typed as MQL: a hint, no compile error.
func TestShellBuiltins(t *testing.T) {
	for _, word := range []string{"help", "clear", "exit", "quit", "help packages"} {
		m, ran := shellModel(t)
		typeText(m, word)
		enter(m)
		assert.Empty(t, *ran, word)
		text := dockText(m)
		assert.Contains(t, text, "Use /help, /clear, /quit", word)
		assert.NotContains(t, text, "compile", word)
		assert.Empty(t, m.agent.input, word)
	}
}

// /help keeps the commands and keys, and points to /help <resource>;
// /help mql lists the resources, /help <resource> fields and methods, in
// Ask mode too, without an agent.
func TestHelpResources(t *testing.T) {
	m := completeModel(t, 140, 45)
	m.agent.mql = false
	m.agent.input = "/help"
	enter(m)
	text := dockText(m)
	assert.Contains(t, text, "/help <resource> · MQL resources and fields")
	assert.Contains(t, text, "ctrl+c")

	m.agent.input = "/help mql"
	enter(m)
	m.agent.entries[len(m.agent.entries)-1].open = true
	text = dockText(m)
	assert.Contains(t, text, "packages")
	assert.Contains(t, text, "users")

	m.agent.input = "/help packages"
	enter(m)
	m.agent.entries[len(m.agent.entries)-1].open = true
	text = dockText(m)
	assert.Contains(t, text, "packages (a list of package)")
	assert.Contains(t, text, "(a list of package)")
	assert.Contains(t, text, "methods:")
	assert.Contains(t, text, "where")

	m.agent.input = "/help users.groups"
	enter(m)
	m.agent.entries[len(m.agent.entries)-1].open = true
	assert.Contains(t, dockText(m), "fields:")

	m.agent.input = "/help nosuch"
	enter(m)
	assert.Contains(t, dockText(m), `no resource "nosuch": /help mql lists them`)
}

// Resource names complete after /help.
func TestHelpComplete(t *testing.T) {
	m := completeModel(t, 140, 45)
	typeText(m, "/help pack")
	require.True(t, m.suggestOpen())
	var got []string
	for _, s := range m.agent.sug.list {
		got = append(got, s.Text)
	}
	assert.Equal(t, []string{"package", "packages"}, got)
	m.Update(key("down"))
	m.Update(key("tab"))
	assert.Equal(t, "/help packages", m.agent.input)
}

// A block left open goes on on a new line, indented, and is not sent.
func TestIncompleteContinues(t *testing.T) {
	m, ran := shellModel(t)
	typeText(m, "users {")
	enter(m)
	assert.Empty(t, *ran, "not sent")
	assert.Equal(t, "users {\n  ", m.agent.input)

	// with completions open after "{", enter still goes on a new line
	m2 := completeModel(t, 140, 45)
	complete(m2, "users { ")
	require.True(t, m2.suggestOpen())
	enter(m2)
	assert.Equal(t, "users { \n  ", m2.agent.input)
	typeText(m, "name }")
	enter(m)
	assert.Len(t, *ran, 1, "sent")
	assert.Contains(t, dockText(m), "⏺ users {\n    name }\n  ⎿  1 user", "both lines, the second under the first")
	assert.Empty(t, m.agent.input)
}

// ? on an empty input is /help in the menu; ctrl+l and /clear clear the
// chat.
func TestShellKeys(t *testing.T) {
	m := completeModel(t, 140, 45)
	m.Update(key("?"))
	assert.Equal(t, "/help", m.agent.input)
	assert.True(t, m.menuOpen())
	assert.Equal(t, "help", m.agent.menuItems()[0].name)

	m.agent.input = ""
	typeText(m, "packages")
	enter(m)
	require.NotEmpty(t, m.agent.entries)
	m.Update(key("ctrl+l"))
	assert.Empty(t, m.agent.entries)

	typeText(m, "users")
	enter(m)
	m.agent.input = "/clear"
	enter(m)
	assert.Empty(t, m.agent.entries)
}

// ctrl+r with text typed finds what was sent with it, older on each press.
func TestHistorySearch(t *testing.T) {
	m := completeModel(t, 140, 45)
	for _, q := range []string{"packages { name }", "users { name }", "packages.length"} {
		m.agent.input = q
		enter(m)
	}
	typeText(m, "pack")
	m.Update(key("ctrl+r"))
	assert.Equal(t, "packages.length", m.agent.input)
	m.Update(key("ctrl+r"))
	assert.Equal(t, "packages { name }", m.agent.input)
	m.Update(key("ctrl+r"))
	assert.Equal(t, "packages { name }", m.agent.input, "no older one")
	assert.Contains(t, dockText(m), `nothing sent this session holds "pack"`)
}

// The input and the echoed query are colored as cnspec shell colors MQL.
func TestHighlight(t *testing.T) {
	withProfile(t, 3) // ANSI256
	got := highlightMQL(`users.where(name == "root") { uid }`)
	assert.Equal(t, `users.where(name == "root") { uid }`, ansi.Strip(got))
	for _, part := range []string{
		hlResource.Render("u"), hlKeyword.Render("w"), hlString.Render(`"`), hlOperator.Render("="), hlBracket.Render("{"),
	} {
		assert.Contains(t, got, part)
	}
	assert.Nil(t, mqlStyles("x")[0], "plain")
}

// Assertions and errors as cnspec shell prints them, under their line.
func TestAssertionAndErrorGolden(t *testing.T) {
	failed := "[failed] users.all()\n  actual:   [\n    0: user name=\"nobody\" gid=-2 uid=-2 \n  ]"
	ok := "[ok] value: true"
	sshd := "[failed] sshd.config.params[PermitRootLogin] == \"no\"\n  expected: == \"no\"\n  actual:   _"
	assert.Equal(t, failed, shellPrinted(failed))
	assert.Empty(t, shellPrinted(`{"a":1}`), "plain results stay JSON")
	for _, w := range []int{140, 49} {
		m := completeModel(t, w, 45)
		a := m.agent
		a.entries = []chatEntry{
			{kind: chatMQL, text: "users.all(uid >= 0)"}, {kind: chatResult, text: failed},
			{kind: chatMQL, text: "users.all(uid >= -2)"}, {kind: chatResult, text: ok},
			{kind: chatMQL, text: `sshd.config.params["PermitRootLogin"] == "no"`}, {kind: chatResult, text: sshd},
			{kind: chatMQL, text: "nosuch"}, {kind: chatError, text: "failed to compile MQL: cannot find resource for identifier 'nosuch'"},
			{kind: chatMQL, text: "users {\n  groups { name }\n}"}, {kind: chatResult, text: `[{"groups":[{"name":"staff"}]}]`},
		}
		lines, _ := a.transcript(w)
		got := ansi.Strip(strings.Join(lines, "\n")) + "\n"
		path := "testdata/shellmode-" + map[int]string{140: "140", 49: "49"}[w] + ".golden"
		if *updateGolden {
			require.NoError(t, os.WriteFile(path, []byte(got), 0o600))
		}
		want, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, string(want), got)
		for _, l := range strings.Split(got, "\n") {
			assert.LessOrEqual(t, ansi.StringWidth(l), w)
		}
	}
}
