// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

// Escape sequences a terminal acts on: OSC 52 writes the clipboard, OSC 0
// sets the window title, CSI 2J clears the screen.
const (
	osc52    = "\x1b]52;c;cHduZWQ=\x07"
	oscTitle = "\x1b]0;HACKED\x07"
	csiClear = "\x1b[2J"
	c1CSI    = "\u009b2J"
)

// noEscapes asserts a frame has only colours and styles.
func noEscapes(t *testing.T, view, where string) {
	t.Helper()
	for _, bad := range []string{"\x1b]", "\x1b[2J", "\x07", "\u009b"} {
		assert.NotContains(t, view, bad, where)
	}
}

func TestCleanAndSafeFrame(t *testing.T) {
	assert.Equal(t, "a]52;c;cHduZWQ= b\n\tc", clean("a"+osc52+" b\n\tc"))
	assert.Equal(t, "2J", clean(c1CSI))
	assert.Equal(t, "plain", clean("plain"))
	assert.Equal(t, `run \x1b[2J`, visible("run "+csiClear))

	styled := styleAccent.Render("ok") + " " + styleError.Bold(true).Render("x")
	assert.Equal(t, styled, safeFrame(styled), "colours and styles stay")
	got := safeFrame(styled + osc52 + oscTitle + csiClear + c1CSI + "\x9b")
	noEscapes(t, got, "safeFrame")
	assert.True(t, strings.HasPrefix(got, styled))
}

// The agent's text, thoughts, tool titles, plan, commands and permission
// requests reach the screen without escape sequences.
func TestAgentEscapes(t *testing.T) {
	m, _ := agentModel(t)
	m.agent.expanded, m.dockFocus = true, true
	evil := osc52 + oscTitle + csiClear + c1CSI
	m.agent.update(acp.UpdateAgentMessageText("hello " + evil + " end"))
	m.agent.update(acp.UpdateAgentThoughtText("think " + evil))
	m.agent.update(acp.SessionUpdate{ToolCall: &acp.SessionUpdateToolCall{ToolCallId: "x", Title: "tool " + evil}})
	m.agent.update(acp.SessionUpdate{Plan: &acp.SessionUpdatePlan{Entries: []acp.PlanEntry{{Content: "step " + evil}}}})
	m.agent.setCommands([]acp.AvailableCommand{{Name: "review", Description: "review " + evil}})
	for _, e := range m.agent.entries {
		noEscapes(t, e.text, "entry")
	}
	noEscapes(t, m.agent.commands[0].Description, "command")
	noEscapes(t, m.View(), "conversation")

	m.agent.event(agent.PermissionEvent{Request: acp.RequestPermissionRequest{
		ToolCall: acp.ToolCallUpdate{ToolCallId: "p", Title: acp.PatchSet("read " + evil)},
	}, Reply: make(chan acp.PermissionOptionId, 1)})
	noEscapes(t, m.View(), "permission request")
}

// Report data (asset, policy and check names) is cleaned when the results
// are built.
func TestReportEscapes(t *testing.T) {
	coll := reportfixture.Sample()
	for _, a := range coll.Assets {
		a.Name = "host" + osc52
	}
	for _, q := range coll.Bundle.Queries {
		q.Title = "chk" + oscTitle
	}
	for _, p := range coll.Bundle.Policies {
		p.Name = "pol" + osc52
	}
	m := newModel(nil, Options{})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.showResults(coll)
	noEscapes(t, m.View(), "assets")
	m.Update(key("enter"))
	noEscapes(t, m.View(), "policies")
	m.Update(key("enter"))
	noEscapes(t, m.View(), "checks")
	m.Update(key("right"))
	noEscapes(t, m.View(), "details")
}

// Query results are cleaned after the JSON is decoded: strings and tables.
func TestResultLinesEscapes(t *testing.T) {
	for _, js := range []string{
		`"line \u001b]52;c;cHduZWQ=\u0007 x"`,
		`[{"name":"a\u001b]52;c;cHduZWQ=\u0007","v\u001b[2J":"b"},{"name":"c","v":"d"}]`,
		`{"n":"\u009b2J"}`,
	} {
		noEscapes(t, strings.Join(must3(resultLines(js, 80)), "\n"), js)
	}
}

// Asset names in the progress stream are cleaned too.
func TestProgressEscapes(t *testing.T) {
	s := readStream(t, `{"seq":1,"time":"t","event":"scan_start","version":1}
{"seq":2,"time":"t","event":"asset_added","index":"a","name":"web\u001b]52;c;eA==\u0007\u009b2J","platform":"ub\u001b[2Juntu","num":1}
`).snapshot(100)
	noEscapes(t, s.assets[0].name+s.assets[0].platform, "progress")
}

func must3(l []string, _ int, _ string) []string { return l }
