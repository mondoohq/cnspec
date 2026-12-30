// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var updateGolden = flag.Bool("update", false, "write the golden files")

// stepsChat is a chat with every kind of step: a table of several rows, a
// query long enough to wrap, a wrapped error, a failed query of the
// agent's, a thought, a tool group, a connection and a finished scan.
func stepsChat() *agentUI {
	a := newAgentUI(nil, nil, "")
	t0 := time.Date(2026, 12, 6, 13, 33, 0, 0, time.UTC)
	a.entries = []chatEntry{
		{kind: chatUser, text: "which zoom is installed, and who can log in?"},
		{kind: chatThought, text: "The user asks about Zoom. I will query the packages.", t0: t0, t1: t0.Add(4 * time.Second), chunks: 9},
		{kind: chatMQL, byAgent: true, text: "packages.where(name == /zoom/i) { name version format }", summary: "1 row"},
		{kind: chatResult, text: `[{"packages":[{"name":"Zoom","version":"7.2.5 (90525)","format":"macos"}]}]`},
		{kind: chatMQL, byAgent: true, text: "users.where(shell != /nologin|false/ && uid >= 500) { name uid shell home }", summary: "3 rows"},
		{kind: chatResult, text: `[{"users":[{"name":"alice","uid":501,"shell":"/bin/zsh","home":"/Users/alice"},{"name":"admin","uid":502,"shell":"/bin/bash","home":"/Users/admin"},{"name":"build","uid":503,"shell":"/bin/sh","home":"/Users/build"}]}]`},
		{kind: chatMQL, byAgent: true, text: "users.where(shell != '/nologin') { name shell }", status: acp.ToolCallStatusFailed,
			detail: "1:24: unexpected token \"'\": a string in MQL is in double quotes, e.g. shell != \"/usr/bin/false\""},
		{kind: chatTool, text: "cnspec: check_mql", status: acp.ToolCallStatusCompleted},
		{kind: chatMQL, text: "sshd.config.params['PermitRootLogin'] == 'no' && sshd.config.params['PasswordAuthentication'] == 'no'"},
		{kind: chatError, text: "cannot run the query: the resource sshd.config is not available on this computer, which runs macOS 15.2"},
		{kind: chatConnect, text: "Connect ssh admin@box", status: acp.ToolCallStatusCompleted, summary: "connected to ubuntu-box"},
		{kind: chatScan, text: "Scan This computer", status: acp.ToolCallStatusCompleted, ref: 1,
			summary: "Scanned This computer · grade F (0) · 17 failed (3 critical)"},
	}
	return a
}

// Every step has its head's text and ⎿ at two cells, and its body at
// five: tables, wrapped queries and errors alike.
func TestStepLayout(t *testing.T) {
	for _, w := range []int{140, 49} {
		a := stepsChat()
		lines, _ := a.transcript(w)
		got := ansi.Strip(strings.Join(lines, "\n")) + "\n"
		got = strings.Join(trimRight(strings.Split(got, "\n")), "\n")
		file := filepath.Join("testdata", fmt.Sprintf("steps-%d.golden", w))
		if *updateGolden {
			require.NoError(t, os.MkdirAll("testdata", 0o755))
			require.NoError(t, os.WriteFile(file, []byte(got), 0o644))
		}
		want, err := os.ReadFile(file)
		require.NoError(t, err, "run go test -run TestStepLayout -update")
		assert.Equal(t, string(want), got, "%d columns", w)

		// the rule itself, whatever the golden file says
		inStep := false
		for _, l := range strings.Split(got, "\n") {
			for _, r := range []string{"⏺ ", "✗ ", "✓ ", "✻ "} {
				if strings.HasPrefix(l, r) {
					inStep = true
				}
			}
			switch {
			case l == "":
				inStep = false
			case strings.HasPrefix(l, "  ⎿"):
				assert.True(t, strings.HasPrefix(l, "  ⎿  "), "%d: %q", w, l)
			case inStep && !strings.HasPrefix(l, "  "):
				if !strings.HasPrefix(l, "⏺ ") && !strings.HasPrefix(l, "✗ ") && !strings.HasPrefix(l, "✓ ") && !strings.HasPrefix(l, "✻ ") {
					t.Errorf("%d: a step's line back at column 0: %q", w, l)
				}
			}
			assert.LessOrEqual(t, ansi.StringWidth(l), w, "%q", l)
		}
	}
}

// Thinking streams as "Thinking…", ends as "Thought for 4s ›" that opens,
// and without text has no line.
func TestThoughtLine(t *testing.T) {
	a := newAgentUI(nil, nil, "")
	a.busy = true
	a.appendText(chatThought, "  ")
	lines, _ := a.transcript(80)
	assert.NotContains(t, ansi.Strip(strings.Join(lines, "\n")), "Thinking", "no text, no line")
	a.appendText(chatThought, "Let me look at the packages.")
	lines, _ = a.transcript(80)
	assert.Contains(t, ansi.Strip(lines[0]), "Thinking…")
	a.entries[0].t1 = a.entries[0].t0.Add(4 * time.Second)
	a.busy = false
	lines, hits := a.transcript(80)
	assert.Equal(t, "✻ Thought for 4s ›", ansi.Strip(lines[0]))
	require.Len(t, hits, 1)
	a.entries[0].open = true
	lines, _ = a.transcript(80)
	assert.Equal(t, "  ⎿  Let me look at the packages.", ansi.Strip(lines[1]))
}

func trimRight(l []string) []string {
	for i := range l {
		l[i] = strings.TrimRight(l[i], " ")
	}
	return l
}
