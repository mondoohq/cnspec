// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pi runs with only cnspec's tools: no built-in tool, no extension or
// skill of the user's, no project files, nothing saved, and the bridge's
// environment in a private file, never on the command line.
func TestPiArgs(t *testing.T) {
	servers := []acp.McpServer{{Stdio: &acp.McpServerStdio{
		Name: "cnspec", Command: "/opt/cnspec", Args: []string{BridgeCommand},
		Env: []acp.EnvVariable{{Name: EnvSocket, Value: "/tmp/s"}, {Name: EnvTokenFile, Value: "/tmp/token"}},
	}}}
	dir := t.TempDir()
	args, err := piArgs("u-1", dir, servers, []string{"github"}, "INSTRUCTIONS")
	require.NoError(t, err)
	at := func(flag string) []string {
		var out []string
		for i, a := range args {
			if a == flag && i+1 < len(args) {
				out = append(out, args[i+1])
			}
		}
		return out
	}
	assert.Equal(t, []string{"rpc"}, at("--mode"))
	for _, f := range []string{"--no-session", "--no-extensions", "--no-skills", "--no-prompt-templates",
		"--no-context-files", "--no-themes", "--no-approve", "--offline", "--no-builtin-tools"} {
		assert.Contains(t, args, f)
	}
	assert.NotContains(t, args, "--approve")
	assert.Equal(t, []string{"mcp__cnspec__*"}, at("--tools"), "only cnspec's tools: no read, bash, edit, write, codemode or tool_search")
	assert.NotContains(t, at("--tools")[0], ",", "one pattern")
	exts := at("-e")
	require.Len(t, exts, 2)
	assert.Equal(t, "builtin:mcp", exts[0], "the only built-in extension")

	ext := exts[1]
	assert.Equal(t, dir, filepath.Dir(ext))
	fi, err := os.Stat(ext)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	src, err := os.ReadFile(ext)
	require.NoError(t, err)
	assert.Contains(t, string(src), `pi.registerMcpServer("cnspec", {`)
	assert.Contains(t, string(src), `"exposure":"direct"`)
	assert.Contains(t, string(src), `"`+EnvTokenFile+`":"/tmp/token"`)
	joined := strings.Join(args, " ")
	assert.NotContains(t, joined, "/tmp/token", "the bridge's environment stays off the command line")
	assert.NotContains(t, joined, "/tmp/s ")

	prompt := at("--system-prompt")
	require.Len(t, prompt, 1)
	data, err := os.ReadFile(prompt[0])
	require.NoError(t, err)
	assert.Equal(t, "INSTRUCTIONS", string(data))

	// a server of the user's named like cnspec's would replace it
	_, err = piArgs("u-2", dir, servers, []string{"cnspec"}, "")
	require.ErrorContains(t, err, `pi has an MCP server named "cnspec"`)
	_, err = piArgs("u-3", dir, nil, nil, "")
	require.Error(t, err)
}

func TestPiDetect(t *testing.T) {
	bin, home := t.TempDir(), t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", "")
	require.NoError(t, os.WriteFile(filepath.Join(bin, "pi"), []byte("#!/bin/sh\n"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".pi", "agent"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".pi", "agent", "settings.json"),
		[]byte(`{"defaultProvider":"ollama","defaultModel":"qwen3.5:4b"}`), 0o600))
	found := Detect(bin, home)
	i := slices.IndexFunc(found, func(f Found) bool { return f.ID == "pi" })
	require.GreaterOrEqual(t, i, 0)
	assert.Equal(t, "ollama/qwen3.5:4b", found[i].Model)
	assert.Equal(t, adapterPi, found[i].Adapter)
	assert.True(t, found[i].SystemPrompt, "the instructions go in the system prompt")
}

// Dialogs an extension opens are answered no: nobody is there to answer.
func TestPiDialogs(t *testing.T) {
	m := &piMapper{}
	_, end, reply := m.line([]byte(`{"type":"extension_ui_request","id":"x1","method":"confirm","title":"Allow?"}`))
	assert.Nil(t, end)
	assert.Equal(t, map[string]any{"type": "extension_ui_response", "id": "x1", "cancelled": true}, reply)
	_, _, reply = m.line([]byte(`{"type":"extension_ui_request","id":"x2","method":"notify","message":"MCP servers need attention","notifyType":"warning"}`))
	assert.Nil(t, reply)
	_, _, _ = m.line([]byte(`{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"connection refused"}}`))
	_, end, _ = m.line([]byte(`{"type":"agent_settled","aborted":false}`))
	require.NotNil(t, end)
	assert.EqualError(t, end.err, "pi: connection refused (MCP servers need attention)")
	_, _, _ = m.line([]byte(`{"id":"p","type":"response","command":"prompt","success":false,"error":"busy"}`))
	_, end, _ = m.line([]byte(`{"id":"p","type":"response","command":"prompt","success":false,"error":"busy"}`))
	assert.EqualError(t, end.err, "pi: busy")
}

func TestPiMapping(t *testing.T) {
	run := func(name string) (string, []acp.SessionUpdate, []turnEnd) {
		m := &piMapper{}
		var ends []turnEnd
		text, us, _ := replay(t, name, func(b []byte) ([]acp.SessionUpdate, bool) {
			us, end, _ := m.line(b)
			if end != nil {
				ends = append(ends, *end)
			}
			return us, end != nil
		})
		return text, us, ends
	}

	text, _, ends := run("pi-text.jsonl")
	assert.Contains(t, strings.ToLower(text), "ok")
	require.Len(t, ends, 1)
	assert.Equal(t, acp.StopReasonEndTurn, ends[0].stop)
	assert.NoError(t, ends[0].err)

	text, us, ends := run("pi-tool.jsonl")
	assert.NotEmpty(t, text)
	var start *acp.SessionUpdateToolCall
	var statuses []acp.ToolCallStatus
	thought := false
	for _, u := range us {
		if u.ToolCall != nil {
			start = u.ToolCall
		}
		if u.ToolCallUpdate != nil {
			if st, ok := u.ToolCallUpdate.Status.Value(); ok {
				statuses = append(statuses, st)
			}
		}
		thought = thought || u.AgentThoughtChunk != nil
	}
	require.NotNil(t, start)
	assert.Equal(t, "cnspec: search", start.Title)
	assert.Equal(t, acp.ToolKindSearch, start.Kind)
	assert.Equal(t, []acp.ToolCallStatus{acp.ToolCallStatusInProgress, acp.ToolCallStatusCompleted}, statuses)
	assert.True(t, thought, "the model's thinking streams as thoughts")
	require.Len(t, ends, 1)
	assert.Equal(t, acp.StopReasonEndTurn, ends[0].stop)

	_, _, ends = run("pi-cancel.jsonl")
	require.Len(t, ends, 1)
	assert.Equal(t, acp.StopReasonCancelled, ends[0].stop)
	assert.NoError(t, ends[0].err)
}
