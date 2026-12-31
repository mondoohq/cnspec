// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/forms"
)

func testTool(name string, info Info, call func(context.Context) (string, error)) Tool {
	return tool(name, info, "a test tool", obj(map[string]any{}), func(ctx context.Context, _ noArgs) (string, error) { return call(ctx) })
}

func returns(s string) func(context.Context) (string, error) {
	return func(context.Context) (string, error) { return s, nil }
}

func TestRegistryAdd(t *testing.T) {
	read := Info{Effect: Reads, Did: "read it"}
	reg, err := NewRegistry(testTool("one", read, returns("")))
	require.NoError(t, err)

	noCall := testTool("two", read, returns(""))
	noCall.Call = nil
	for want, bad := range map[string]Tool{
		"name is taken":     testTool("one", read, returns("")),
		"lowercase":         testTool("Two tools", read, returns("")),
		"a call":            noCall,
		"what effect":       testTool("two", Info{Did: "x"}, returns("")),
		"words for the":     testTool("two", Info{Effect: Reads}, returns("")),
		"without one":       testTool("two", Info{Effect: Asks, Did: "asked"}, returns("")),
		"or to be quiet":    testTool("two", Info{Effect: Reads, Did: "x", Quiet: true}, returns("")),
		`tool "two-again":`: testTool("two-again", Info{}, returns("")),
	} {
		assert.ErrorContains(t, reg.Add(testTool("fine", read, returns("")), bad), want)
	}
	assert.Len(t, reg.Tools(), 1, "all or none")

	// a tool from elsewhere is described and worded like cnspec's own
	require.NoError(t, reg.Add(testTool("late", Info{Effect: Changes, Did: "changed it"}, returns(""))))
	assert.Equal(t, "changed it", reg.Did("mcp__cnspec__late"))
	assert.Equal(t, "read it", reg.Did("cnspec: one {}"))
	assert.Equal(t, "not ours", reg.Did("not_ours"))
	assert.True(t, reg.Tools()[0].Annotations.ReadOnly)
	assert.False(t, reg.Tools()[1].Annotations.ReadOnly)
}

// What a tool may do decides whether it waits its turn and what a run without
// a user tells the agent, so a change of it is a decision.
func TestToolEffects(t *testing.T) {
	reg, err := NewRegistry(Tools(forms.Catalog(forms.Embedded()), &fakeHost{})...)
	require.NoError(t, err)
	got := map[Effect][]string{}
	for _, tl := range reg.Tools() {
		if tl.Effect != Reads {
			got[tl.Effect] = append(got[tl.Effect], tl.Name)
		}
		if !strings.HasPrefix(tl.Name, "mql-schema-") {
			assert.Contains(t, Instructions(false), tl.Name, "the instructions name every tool")
		}
	}
	assert.Equal(t, map[Effect][]string{
		Runs: {"query", "draft_check", "read_file", "requirements"}, Asks: {"scan", "save_policy"}, Changes: {"show", "close_cnspec"},
	}, got)
}

func TestScanRedact(t *testing.T) {
	for _, tl := range Tools(forms.Catalog(forms.Embedded()), &fakeHost{}) {
		if tl.Name != "scan" {
			continue
		}
		in := map[string]any{"connector": "ssh", "values": map[string]any{"user_host": "admin@example.com", "password": "hunter2"}}
		tl.Redact(in)
		assert.Equal(t, map[string]any{"user_host": "admin@example.com", "password": "••••"}, in["values"])
		in = map[string]any{"connector": "nope", "values": map[string]any{"user_host": "x"}}
		tl.Redact(in)
		assert.Equal(t, map[string]any{"user_host": "••••"}, in["values"])
	}
}

// A call that waits for the user holds up the calls after it that act, not
// those that read, and it can be cancelled.
func TestServeWhileACallWaits(t *testing.T) {
	waiting, release := make(chan struct{}, 1), make(chan struct{})
	reg, err := NewRegistry(
		testTool("wait", Info{Effect: Runs, Did: "x"}, func(ctx context.Context) (string, error) {
			waiting <- struct{}{}
			select {
			case <-release:
				return "released", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}),
		testTool("act", Info{Effect: Changes, Did: "x"}, returns("acted")),
		testTool("read", Info{Effect: Reads, Did: "x"}, returns("was read")))
	require.NoError(t, err)

	inR, in := io.Pipe()
	out, outW := io.Pipe()
	ended := make(chan error, 1)
	go func() {
		ended <- (&MCPServer{Tools: reg.Tools()}).Serve(t.Context(), inR, outW)
		outW.Close()
	}()
	send := func(id, tool string) {
		_, err := io.WriteString(in, `{"jsonrpc":"2.0","id":`+id+`,"method":"tools/call","params":{"name":"`+tool+`"}}`+"\n")
		require.NoError(t, err)
	}
	sc := bufio.NewScanner(out)
	next := func() string {
		require.True(t, sc.Scan())
		var m struct {
			ID     json.RawMessage
			Result struct{ Content []struct{ Text string } }
		}
		require.NoError(t, json.Unmarshal(sc.Bytes(), &m))
		if len(m.Result.Content) == 0 {
			return string(m.ID)
		}
		return string(m.ID) + " " + m.Result.Content[0].Text
	}

	send("1", "wait")
	<-waiting
	send("2", "act")
	send("3", "read")
	assert.Equal(t, "3 was read", next())
	_, err = io.WriteString(in, `{"jsonrpc":"2.0","id":4,"method":"ping"}`+"\n")
	require.NoError(t, err)
	assert.Equal(t, "4", next())
	release <- struct{}{}
	assert.Equal(t, "1 released", next())
	assert.Equal(t, "2 acted", next())

	send(`"five"`, "wait")
	<-waiting
	_, err = io.WriteString(in, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"five"}}`+"\n")
	require.NoError(t, err)
	send("6", "act")
	assert.Equal(t, "6 acted", next(), "no answer to the cancelled call")

	send("7", "wait")
	<-waiting
	in.Close()
	release <- struct{}{}
	assert.Equal(t, "7 released", next(), "a call in progress is answered after the input ended")
	require.NoError(t, <-ended)
}

func TestToolKind(t *testing.T) {
	reg, err := NewRegistry(testTool("read", Info{Effect: Reads, Did: "x"}, returns("")), testTool("run", Info{Effect: Runs, Did: "x"}, returns("")))
	require.NoError(t, err)
	b, err := json.Marshal(reg.Tools())
	require.NoError(t, err)
	var tools []Tool // as the adapter gets them, over MCP
	require.NoError(t, json.Unmarshal(b, &tools))
	assert.Equal(t, acp.ToolKindRead, toolKind(tools, "read"))
	assert.Equal(t, acp.ToolKindOther, toolKind(tools, "run"))
}
