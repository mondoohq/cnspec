// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
)

// toolCaller calls one of the session's cnspec tools, as the MCP bridge
// would.
type toolCaller func(name, args string) (string, error)

// scriptedAgent plays a script for every prompt: it calls the cnspec tools
// and sends updates, and returns how the turn stopped.
type scriptedAgent struct {
	sink   agent.Sink
	call   toolCaller
	script func(ctx context.Context, call toolCaller, say func(acp.SessionUpdate)) acp.StopReason
}

func (f *scriptedAgent) Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{ProtocolVersion: agent.ProtocolVersion}, nil
}

func (f *scriptedAgent) NewSession(context.Context, acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	return acp.NewSessionResponse{SessionId: "s"}, nil
}

func (f *scriptedAgent) Prompt(ctx context.Context, _ acp.PromptRequest) (acp.PromptResponse, error) {
	say := func(u acp.SessionUpdate) { _ = f.sink.SessionUpdate(ctx, acp.SessionNotification{Update: u}) }
	return acp.PromptResponse{StopReason: f.script(ctx, f.call, say)}, nil
}

func (f *scriptedAgent) Cancel(context.Context, acp.CancelNotification) error { return nil }
func (f *scriptedAgent) Close() error                                         { return nil }

// testAsk runs a request through a scripted agent on a fake This computer
// and returns the transcript as JSON, the exit code and the MQL that ran.
func testAsk(t *testing.T, opts AskOptions, script func(context.Context, toolCaller, func(acp.SessionUpdate)) acp.StopReason) (string, int, *[]string) {
	t.Helper()
	catalog := forms.Catalog(forms.Embedded())
	found := []agent.Found{{Spec: agent.Spec{ID: "fake", Name: "Fake Agent"}}}
	if opts.Agent == "" {
		opts.Agent = "fake"
	}
	r := newAsker(catalog, opts, found, nil, "/bin/cnspec")
	ran := fakeShell(t, r.m)
	if r.err == nil {
		fake := &scriptedAgent{script: script}
		a := r.m.agent
		wrap := a.wrap
		a.wrap = func(tools []agent.Tool) []agent.Tool {
			tools = wrap(tools)
			fake.call = func(name, args string) (string, error) {
				i := slices.IndexFunc(tools, func(tl agent.Tool) bool { return tl.Name == name })
				require.GreaterOrEqual(t, i, 0, name)
				return tools[i].Call(context.Background(), json.RawMessage(args))
			}
			return tools
		}
		a.open = func(_ agent.Found, _ string, sink agent.Sink) (agent.Agent, error) {
			fake.sink = sink
			return fake, nil
		}
	}
	var out bytes.Buffer
	require.NoError(t, writeTranscript(&out, r.run(context.Background())))
	return out.String(), r.code(), ran
}

func decode(t *testing.T, s string) AskTranscript {
	t.Helper()
	var tr AskTranscript
	require.NoError(t, json.Unmarshal([]byte(s), &tr))
	return tr
}

func say(text string) acp.SessionUpdate { return acp.UpdateAgentMessageText(text) }

// The transcript is plain on a terminal: every control character is escaped.
func TestAskTranscriptControls(t *testing.T) {
	const text = "a\u009b2J\u009d0;x\u009c\x7f\x1b[2J größe"
	out, _, _ := testAsk(t, AskOptions{Request: "x"},
		func(_ context.Context, _ toolCaller, send func(acp.SessionUpdate)) acp.StopReason {
			send(say(text))
			return acp.StopReasonEndTurn
		})
	for _, r := range out {
		assert.False(t, unicode.IsControl(r) && r != '\n', "%U", r)
	}
	assert.Equal(t, text, decode(t, out).Answer, "it decodes to what the agent said")
}

// An answer without end is cut.
func TestAskAnswerLimit(t *testing.T) {
	out, _, _ := testAsk(t, AskOptions{Request: "x"},
		func(_ context.Context, _ toolCaller, send func(acp.SessionUpdate)) acp.StopReason {
			for range 20 {
				send(say(strings.Repeat("x", 100<<10)))
			}
			return acp.StopReasonCancelled
		})
	tr := decode(t, out)
	assert.LessOrEqual(t, len(tr.Answer), maxStreamed)
	assert.Contains(t, tr.Error, "over 1 MB")
}

func TestAskTranscriptShape(t *testing.T) {
	out, code, _ := testAsk(t, AskOptions{Request: "who has a shell?"},
		func(_ context.Context, call toolCaller, send func(acp.SessionUpdate)) acp.StopReason {
			send(acp.UpdateAgentThoughtText("let me look"))
			time.Sleep(20 * time.Millisecond)
			res, err := call("query", `{"mql":"users { name shell }"}`)
			if err != nil || !strings.HasPrefix(res, "Summary: ") {
				send(say("the query failed"))
			}
			_, _ = call("mql-compiler", `{"mql":"users { nme }"}`)
			send(say("root uses "))
			send(say("/bin/bash."))
			return acp.StopReasonEndTurn
		})
	assert.Equal(t, 0, code)

	var raw map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &raw))
	var keys []string
	for k := range raw {
		keys = append(keys, k)
	}
	assert.ElementsMatch(t, []string{"version", "cnspec_version", "agent", "model", "request", "answer", "thoughts_ms",
		"tool_calls", "scan_offers", "declined_commands", "stopped", "error", "duration_ms"}, keys)
	assert.Equal(t, float64(1), raw["version"])
	assert.Equal(t, []any{}, raw["scan_offers"], "lists are never null")
	assert.Equal(t, []any{}, raw["declined_commands"])

	tr := decode(t, out)
	assert.Equal(t, "fake", tr.Agent)
	assert.Equal(t, "who has a shell?", tr.Request)
	assert.Equal(t, "root uses /bin/bash.", tr.Answer)
	assert.Equal(t, "done", tr.Stopped)
	assert.Empty(t, tr.Error)
	assert.GreaterOrEqual(t, tr.ThoughtsMs, int64(15))
	assert.Positive(t, tr.DurationMs)
	require.Len(t, tr.ToolCalls, 2)
	q := tr.ToolCalls[0]
	assert.Equal(t, "query", q.Tool)
	assert.JSONEq(t, `{"mql":"users { name shell }"}`, string(q.Input))
	assert.NotEmpty(t, q.Summary)
	assert.NotContains(t, q.Summary, "Summary:")
	assert.Empty(t, q.Error)
	assert.Equal(t, "mql-compiler", tr.ToolCalls[1].Tool)

	for _, c := range tr.ToolCalls {
		var in map[string]any
		assert.NoError(t, json.Unmarshal(c.Input, &in), "input is an object")
	}
}

func TestAskDeclinesCommands(t *testing.T) {
	const src = `command("id").stdout`
	script := func(_ context.Context, call toolCaller, send func(acp.SessionUpdate)) acp.StopReason {
		_, err := call("query", `{"mql":"command(\"id\").stdout"}`)
		if err != nil {
			send(say("denied: " + err.Error()))
		} else {
			send(say("it ran"))
		}
		return acp.StopReasonEndTurn
	}

	out, code, ran := testAsk(t, AskOptions{Request: "who am I?"}, script)
	tr := decode(t, out)
	assert.Equal(t, 0, code)
	assert.Equal(t, []string{src}, tr.DeclinedCommands)
	require.Len(t, tr.ToolCalls, 1)
	assert.Contains(t, tr.ToolCalls[0].Error, "the user denied this query")
	assert.Contains(t, tr.Answer, "denied")
	assert.NotContains(t, *ran, src, "nothing ran")

	out, _, ran = testAsk(t, AskOptions{Request: "who am I?", Commands: "allow"}, script)
	tr = decode(t, out)
	assert.Empty(t, tr.DeclinedCommands)
	assert.Equal(t, "it ran", tr.Answer)
	assert.Contains(t, *ran, src)
}

func TestAskRecordsScanOffers(t *testing.T) {
	var heard string
	out, code, _ := testAsk(t, AskOptions{Request: "check my github org acme"},
		func(_ context.Context, call toolCaller, send func(acp.SessionUpdate)) acp.StopReason {
			heard, _ = call("scan", `{"connector":"github","values":{"kind":"org","name":"acme"},"reason":"to check acme"}`)
			_, _ = call("scan", `{}`)
			send(say("offered"))
			return acp.StopReasonEndTurn
		})
	assert.Equal(t, 0, code)
	assert.Equal(t, "The user cancelled the offer: nothing ran. Answer from what you know.", heard, "the agent hears nobody started it")
	tr := decode(t, out)
	assert.Equal(t, []AskOffer{
		{Connector: "github", Mode: "scan", Values: map[string]any{"kind": "org", "name": "acme"}, Policies: []string{}},
		{Connector: "local", Mode: "scan", Values: map[string]any{}, Policies: []string{}},
	}, tr.ScanOffers)
	assert.Equal(t, "done", tr.Stopped)
}

func TestAskToolLimit(t *testing.T) {
	out, code, _ := testAsk(t, AskOptions{Request: "why?"},
		func(context.Context, toolCaller, func(acp.SessionUpdate)) acp.StopReason {
			return acp.StopReasonMaxTurnRequests
		})
	assert.Equal(t, 0, code)
	assert.Equal(t, "tool_limit", decode(t, out).Stopped)
}

func TestAskTimeout(t *testing.T) {
	start := time.Now()
	out, code, _ := testAsk(t, AskOptions{Request: "hold on", Timeout: 300 * time.Millisecond},
		func(ctx context.Context, _ toolCaller, send func(acp.SessionUpdate)) acp.StopReason {
			send(say("thinking it over"))
			<-ctx.Done()
			return acp.StopReasonCancelled
		})
	assert.Less(t, time.Since(start), 10*time.Second)
	assert.Equal(t, 0, code, "the run finished")
	tr := decode(t, out)
	assert.Equal(t, "timeout", tr.Stopped)
	assert.Equal(t, "thinking it over", tr.Answer, "what came so far stays")
}

func TestAskSetupErrors(t *testing.T) {
	out, code, _ := testAsk(t, AskOptions{Request: "hi", Agent: "nope"}, nil)
	assert.Equal(t, 2, code)
	tr := decode(t, out)
	assert.Equal(t, "error", tr.Stopped)
	assert.Contains(t, tr.Error, `agent "nope" not found; found: fake`)

	out, code, _ = testAsk(t, AskOptions{Request: "hi", Commands: "maybe"}, nil)
	assert.Equal(t, 2, code)
	assert.Contains(t, decode(t, out).Error, "--commands is deny or allow")

	// This computer cannot connect
	catalog := forms.Catalog(forms.Embedded())
	r := newAsker(catalog, AskOptions{Request: "hi", Agent: "fake"}, []agent.Found{{Spec: agent.Spec{ID: "fake", Name: "Fake"}}}, nil, "/bin/cnspec")
	r.m.shell.connect = func(command) (*mqlshell.Session, error) { return nil, errors.New("provider not installed") }
	tr = r.run(context.Background())
	assert.Equal(t, 2, r.code())
	assert.Equal(t, "error", tr.Stopped)
	assert.Contains(t, tr.Error, "cannot connect to This computer: provider not installed")
}

func TestAskAgentFailsToStart(t *testing.T) {
	catalog := forms.Catalog(forms.Embedded())
	r := newAsker(catalog, AskOptions{Request: "hi", Agent: "fake"}, []agent.Found{{Spec: agent.Spec{ID: "fake", Name: "Fake"}}}, nil, "/bin/cnspec")
	fakeShell(t, r.m)
	r.m.agent.open = func(agent.Found, string, agent.Sink) (agent.Agent, error) {
		return nil, errors.New("model server down")
	}
	tr := r.run(context.Background())
	assert.Equal(t, 2, r.code())
	assert.Equal(t, "error", tr.Stopped)
	assert.Contains(t, tr.Error, "model server down")
}

func TestAskKeepsSecretsOut(t *testing.T) {
	const secret = "hunter2-very-secret"
	var mu sync.Mutex
	var errs []string
	out, _, _ := testAsk(t, AskOptions{Request: "scan my server"},
		func(_ context.Context, call toolCaller, send func(acp.SessionUpdate)) acp.StopReason {
			for _, args := range []string{
				`{"connector":"ssh","values":{"user@host":"root@box","password":"` + secret + `"}}`,
				`{"connector":"ssh","values":{"pass":"` + secret + `"}}`,
				`{"connector":"nosuch","values":{"token":"` + secret + `"}}`,
			} {
				_, err := call("scan", args)
				mu.Lock()
				errs = append(errs, errString(err))
				mu.Unlock()
			}
			send(say("I need the password in the form"))
			return acp.StopReasonEndTurn
		})
	for _, e := range errs {
		assert.NotEmpty(t, e, "each call is refused")
	}
	assert.NotContains(t, out, secret)
	tr := decode(t, out)
	assert.Empty(t, tr.ScanOffers, "a refused call offers nothing")
	require.Len(t, tr.ToolCalls, 3)
	var in struct{ Values map[string]string }
	require.NoError(t, json.Unmarshal(tr.ToolCalls[0].Input, &in))
	assert.Equal(t, map[string]string{"user@host": "root@box", "password": "••••"}, in.Values, "plain values stay")
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestAskClose(t *testing.T) {
	out, code, _ := testAsk(t, AskOptions{Request: "bye"},
		func(_ context.Context, call toolCaller, send func(acp.SessionUpdate)) acp.StopReason {
			_, err := call("close_cnspec", `{}`)
			if err == nil {
				send(say("closing"))
			}
			return acp.StopReasonEndTurn
		})
	assert.Equal(t, 0, code)
	tr := decode(t, out)
	assert.Equal(t, "closing", tr.Answer)
	assert.Equal(t, "done", tr.Stopped)
}

func TestUntimed(t *testing.T) {
	assert.Equal(t, "1 package · name, version", untimed("1 package · name, version · 6.4s"))
	assert.Equal(t, "1 package · name, version", untimed("1 package · name, version · 1m2.5s"))
	assert.Equal(t, "1 package · name, version", untimed("1 package · name, version"))
}

func TestAskModes(t *testing.T) {
	const get = `http.get("https://a.example").body`
	const both = `command("id").stdout == http.get("https://a.example").body`
	script := func(_ context.Context, call toolCaller, send func(acp.SessionUpdate)) acp.StopReason {
		for _, src := range []string{get, both} {
			args, _ := json.Marshal(map[string]string{"mql": src})
			_, _ = call("query", string(args))
		}
		return acp.StopReasonEndTurn
	}
	for name, c := range map[string]struct {
		opts              AskOptions
		commands, network []string
		ran               []string
	}{
		"auto":                      {AskOptions{}, []string{both}, nil, []string{get}},
		"auto, commands allowed":    {AskOptions{Commands: "allow"}, []string{}, nil, []string{get, both}},
		"approve":                   {AskOptions{Mode: mqlshell.ModeApprove}, []string{both}, []string{get}, nil},
		"approve, commands allowed": {AskOptions{Mode: mqlshell.ModeApprove, Commands: "allow"}, []string{}, []string{get, both}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			c.opts.Request = "what does the page say?"
			out, code, ran := testAsk(t, c.opts, script)
			tr := decode(t, out)
			assert.Equal(t, 0, code)
			assert.Equal(t, c.commands, tr.DeclinedCommands)
			assert.Equal(t, c.network, tr.DeclinedNetwork)
			assert.Equal(t, c.ran, *ran)
		})
	}
}
