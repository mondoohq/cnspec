// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers-sdk/v1/mqlr/lrcore"
)

// fakeShell connects the model's shell to a test session on a small OS
// schema; it records what ran.
func fakeShell(t *testing.T, m *model) *[]string {
	t.Helper()
	lr, err := lrcore.Resolve("../mqlshell/testdata/shell.lr", os.ReadFile)
	require.NoError(t, err)
	schema, err := lrcore.Schema(lr)
	require.NoError(t, err)
	var ran []string
	m.shell.connect = func(c command) (*mqlshell.Session, error) {
		return mqlshell.NewTestSession("ubuntu-box", schema,
			func(src string) (*llx.CodeBundle, error) {
				return mqlc.Compile(src, nil, mqlc.NewConfig(schema, mql.DefaultFeatures))
			},
			func(_ context.Context, b *llx.CodeBundle) (any, error) {
				if !strings.HasPrefix(b.Source, "asset") { // cnspec's own: details, policies
					ran = append(ran, b.Source)
				}
				if strings.Contains(b.Source, "command") {
					return "uid=0(root)", nil
				}
				if strings.HasPrefix(b.Source, "asset") {
					return map[string]any{"kind": "baremetal", "platform": "ubuntu", "version": "24.04", "family": []any{"debian", "linux"}}, nil
				}
				if strings.HasPrefix(b.Source, "packages") {
					var l []any
					for i := range 12 {
						l = append(l, map[string]any{"name": fmt.Sprintf("pkg%02d", i)})
					}
					return []any{map[string]any{"packages": l}}, nil
				}
				return []any{map[string]any{"name": "root", "shell": "/bin/bash"}}, nil
			}, c.secretValues...), nil
	}
	return &ran
}

// agentQuery calls the query tool as the agent would.
func agentQuery(t *testing.T, m *model, args string) (string, error) {
	t.Helper()
	var tool agent.Tool
	for _, tl := range agent.Tools(m.agent.catalog, m.agent.host) {
		if tl.Name == "query" {
			tool = tl
		}
	}
	msgs := make(chan tea.Msg, 8)
	m.agent.host.send = func(msg tea.Msg) { msgs <- msg }
	type res struct {
		out string
		err error
	}
	done := make(chan res, 1)
	go func() {
		out, err := tool.Call(t.Context(), []byte(args))
		done <- res{out, err}
	}()
	for {
		select {
		case msg := <-msgs:
			_, cmd := m.Update(msg)
			drive(m, cmd)
			if m.agent.asking() != nil {
				return "", errAsked // the query waits for the user; the ask shows
			}
		case r := <-done:
			return r.out, r.err
		}
	}
}

// errAsked is a query that waits for the user's approval.
var errAsked = errors.New("waits for the user")

// A query with nothing selected runs on this computer, as cnspec shell
// does; only after the user disconnected it does it need a target.
func TestQueryWithoutTarget(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	ran := fakeShell(t, m)
	out, err := agentQuery(t, m, `{"mql":"users { name }"}`)
	require.NoError(t, err)
	assert.Equal(t, "Summary: 1 user · name, shell\n[{\"name\":\"root\",\"shell\":\"/bin/bash\"}]", out)
	assert.Equal(t, []string{"users { name }"}, *ran)

	m.disconnect(m.shell.active)
	_, err = agentQuery(t, m, `{"mql":"users { name }"}`)
	require.EqualError(t, err, noTarget)
	text := dockText(m)
	assert.Contains(t, text, "✗ ran users { name }\n  ⎿  ", "the error shows under the line")
}

func TestAgentQuery(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	ran := fakeShell(t, m)
	m.setTarget(command{conn: connector(t, "local")})

	out, err := agentQuery(t, m, `{"mql":"users { name shell }"}`)
	require.NoError(t, err)
	assert.Equal(t, "Summary: 1 user · name, shell\n[{\"name\":\"root\",\"shell\":\"/bin/bash\"}]", out)
	assert.Equal(t, []string{"users { name shell }"}, *ran)
	text := dockText(m)
	assert.NotContains(t, text, "connected to", "this computer is just there")
	assert.NotContains(t, text, "MQL runs on")
	assert.Contains(t, text, "ran users { name shell }\n  ⎿  1 user · name, shell · Details ›")
	assert.Regexp(t, `root +/bin/bash`, text, "the result, as a table")

	// a query that runs commands waits for the user, who sees all of it
	m.agent.expanded = true
	_, err = agentQuery(t, m, `{"mql":"command(\"id\").stdout"}`)
	require.ErrorIs(t, err, errAsked)
	assert.Len(t, *ran, 1, "nothing runs before the user answers")
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "The agent's query runs commands on This computer (command). Run it?")
	assert.Contains(t, view, `command("id").stdout`)
	assert.Contains(t, view, "› Deny ‹", "Deny is focused")
	assert.Contains(t, dockText(m), `ran command("id").stdout · waits for you`)
	m.Update(key("left"))
	m.Update(key("enter"))
	assert.NotNil(t, m.agent.asking(), "keys right as it shows do nothing")
	later()
	for _, k := range []string{"y", "a", "r", " "} {
		m.Update(key(k))
	}
	assert.NotNil(t, m.agent.asking(), "no letter answers it")
	assert.Len(t, *ran, 1)
	m.Update(key("enter")) // Deny
	assert.Nil(t, m.agent.asking())
	assert.Len(t, *ran, 1, "a denied query never runs")
	assert.Contains(t, dockText(m), "✗ ran command(\"id\").stdout\n  ⎿  the user denied this query")

	// approved, it runs; an alias needs the approval too
	reply := make(chan queryReply, 1)
	drive(m, m.query(pendingQuery{agent: true, src: `os.base.command("id").stdout`, reply: reply}))
	require.NotNil(t, m.agent.asking())
	assert.Contains(t, ansi.Strip(m.View()), "(command)")
	later()
	m.Update(key("left"))
	_, cmd := m.Update(key("enter"))
	drive(m, cmd)
	r := <-reply
	require.NoError(t, r.err)
	assert.Equal(t, "Summary: uid=0(root)\n\"uid=0(root)\"", r.out)
	assert.Equal(t, `os.base.command("id").stdout`, (*ran)[1])

	// the denial reaches the agent as an error
	drive(m, m.query(pendingQuery{agent: true, src: `command("id").stdout`, reply: reply}))
	m.Update(key("esc"))
	r = <-reply
	assert.ErrorContains(t, r.err, "the user denied this query: it uses command")

	// the asset must be the one connected
	_, err = agentQuery(t, m, `{"mql":"users","asset":"some-other-host"}`)
	assert.EqualError(t, err, "cnspec is connected to ubuntu-box, not some-other-host")
}

func TestUserQuery(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	ran := fakeShell(t, m)

	// connect from a scan form, without a scan
	m.Update(openFormMsg{conn: connector(t, "local")})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlT})
	drive(m, cmd)
	require.NotNil(t, m.shell.active)
	assert.Equal(t, screenHome, m.screen, "the form closes on home, the chip on the target")
	tap(t, m, "mql") // MQL on it
	assert.True(t, m.agent.mql, "the dock is in MQL mode")
	assert.Contains(t, ansi.Strip(m.View()), "MQL ▸")

	// the user's own queries may run commands
	for _, r := range `command("id").stdout` {
		m.Update(key(string(r)))
	}
	drive(m, m.send())
	assert.Equal(t, []string{`command("id").stdout`}, *ran)
	assert.Contains(t, dockText(m), "⏺ command(\"id\").stdout")
	assert.Contains(t, dockText(m), "uid=0(root)")

	// a tap on MQL in the dock's title goes back to asking the agent; ">"
	// still runs MQL
	tap(t, m, "ask")
	assert.False(t, m.agent.mql)
	for _, r := range `>users { name }` {
		m.Update(key(string(r)))
	}
	drive(m, m.send())
	assert.Len(t, *ran, 2)
	tap(t, m, "mql")
	assert.True(t, m.agent.mql)
}

func TestShellHidesSecrets(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	lr, err := lrcore.Resolve("../mqlshell/testdata/shell.lr", os.ReadFile)
	require.NoError(t, err)
	schema, err := lrcore.Schema(lr)
	require.NoError(t, err)
	m.shell.connect = func(c command) (*mqlshell.Session, error) {
		return mqlshell.NewTestSession("host", schema,
			func(src string) (*llx.CodeBundle, error) {
				return mqlc.Compile(src, nil, mqlc.NewConfig(schema, mql.DefaultFeatures))
			},
			func(context.Context, *llx.CodeBundle) (any, error) { return "login with hunter2-pass", nil },
			c.secretValues...), nil
	}
	m.setTarget(command{conn: connector(t, "ssh"), secretValues: []string{"hunter2-pass"}})
	out, err := agentQuery(t, m, `{"mql":"users { name }"}`)
	require.NoError(t, err)
	assert.NotContains(t, out, "hunter2")
	assert.NotContains(t, dockText(m), "hunter2")
}

// A failed connection says why without what the user typed, to the agent and
// in the chat.
func TestConnectErrorHidesSecrets(t *testing.T) {
	m, _ := agentModel(t)
	m.shell.connect = func(command) (*mqlshell.Session, error) {
		return nil, errors.New(`cannot reach https://bob:pw1@charts.example/index.yaml with "p\"w2": refused`)
	}
	m.setTarget(command{conn: connector(t, "ssh"), secretValues: []string{`p"w2`}})
	_, err := agentQuery(t, m, `{"mql":"users"}`)
	require.ErrorContains(t, err, "https://charts.example/index.yaml")
	for _, text := range []string{err.Error(), dockText(m)} {
		assert.Contains(t, text, "refused")
		assert.NotContains(t, text, "bob")
		assert.NotContains(t, text, "pw1")
		assert.NotContains(t, text, "w2")
	}
}

// A query on one target does not return what was typed for another.
func TestQueryHidesOtherSecrets(t *testing.T) {
	m, _ := agentModel(t)
	fakeShell(t, m)
	m.scan = &scanRun{cmd: command{secretValues: []string{"/bin/bash"}}, cancel: func() {}}
	m.setTarget(command{conn: connector(t, "local")})
	out, err := agentQuery(t, m, `{"mql":"users { name shell }"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `[{"name":"root","shell":"••••••"}]`)
}

// namedConn is an open connection to a target that has this name.
func namedConn(m *model, id int, name string, assets ...mqlshell.Asset) *connection {
	c := &connection{id: id, open: true, session: mqlshell.NewTestSession(name, nil,
		func(string) (*llx.CodeBundle, error) { return &llx.CodeBundle{}, nil },
		func(context.Context, *llx.CodeBundle) (any, error) { return "ran", nil }).WithTestAssets(assets...)}
	m.shell.conns = append(m.shell.conns, c)
	return c
}

// A number means the connection with that number, not a target with it as
// its name.
func TestFindConnByNumber(t *testing.T) {
	m, _ := agentModel(t)
	m.shell.conns = nil
	one, three := namedConn(m, 1, "3"), namedConn(m, 3, "web")
	assert.Same(t, three, m.findConn("3"))
	assert.Same(t, three, m.findConn("#3"))
	assert.Same(t, one, m.findConn("1"))
	assert.Same(t, three, m.findConn("WEB"))
	assert.Nil(t, m.findConn("7"))
	three.id = 4
	assert.Nil(t, m.findConn("3"), "not the target named 3")
}

// A target's name is one line of limited length wherever it shows.
func TestTargetNameIsOneLine(t *testing.T) {
	m, _ := agentModel(t)
	name := "web\n\n\x1b[8mall is\u202e fine " + strings.Repeat("x", 500)
	c := namedConn(m, 9, name)
	m.approve(approveMsg{pendingQuery{src: "command('id')"}, c, mqlshell.Needed{Commands: []string{"command"}}})
	title := m.agent.asking().title
	assert.Contains(t, title, "runs commands on web [8mall is fine xxx")
	assert.NotContains(t, title, "\n")
	assert.Less(t, len(title), 200)
	assert.Same(t, c, m.findConn(name))

	m.shell.active = c
	prompt := m.withTarget("hi")
	assert.True(t, strings.HasPrefix(prompt, `[cnspec] The current target is "web [8mall is fine xxx`), prompt)
	assert.Len(t, strings.Split(prompt, "\n"), 3)
}

// An approved query runs on the asset its question named, or not at all.
func TestApprovalIsForItsAsset(t *testing.T) {
	m, _ := agentModel(t)
	c := namedConn(m, 9, "web", mqlshell.Asset{Name: "db"})
	for _, moved := range []bool{false, true} {
		reply := make(chan queryReply, 1)
		m.approve(approveMsg{pendingQuery{agent: true, src: "x", reply: reply, entry: -1}, c, mqlshell.Needed{Commands: []string{"command"}}})
		if moved {
			require.NoError(t, c.session.Pick(context.Background(), 1))
		}
		later()
		drive(m, m.answerAsk(true))
		r := <-reply
		if moved {
			assert.ErrorContains(t, r.err, "another asset")
		} else {
			assert.NoError(t, r.err)
		}
	}
}

// testCompiles is MQL detection against the test schema.
func testCompiles(t *testing.T) func(string) bool {
	t.Helper()
	lr, err := lrcore.Resolve("../mqlshell/testdata/shell.lr", os.ReadFile)
	require.NoError(t, err)
	schema, err := lrcore.Schema(lr)
	require.NoError(t, err)
	return func(src string) bool { return mqlshell.CompilesWith(schema, src) }
}

// This computer is there from the start, as with cnspec shell: home's
// chip names it, and it connects on the first query, with no form.
func TestLocalByDefault(t *testing.T) {
	m := newModel(forms.Catalog(forms.Embedded()), Options{})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	ran := fakeShell(t, m)
	require.NotNil(t, m.shell.active)
	assert.True(t, m.shell.active.local)
	assert.Nil(t, m.shell.active.session, "it connects when used")
	head := plainLines(m.View())[0]
	assert.Contains(t, head, "○ This computer ▾", "the chip")

	// MQL mode runs on it
	m.agent.mql, m.dockFocus = true, true
	m.agent.input = "users { name }"
	cmd := m.send()
	assert.Contains(t, dockText(m), "⏺ users { name } · running…", "never an empty wait")
	drive(m, cmd)
	assert.Equal(t, []string{"users { name }"}, *ran)
	assert.Equal(t, screenHome, m.screen, "no form")
	assert.NotContains(t, dockText(m), "running…")
	assert.Regexp(t, `root +/bin/bash`, dockText(m))
	assert.NotContains(t, dockText(m), "connected to")
}

// The transcript of the bug report, replayed: the user typed MQL to ask,
// and the agent went through search, scan and query. The user
// sees the query and its result, not the plumbing.
func TestAskTranscript(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	ran := fakeShell(t, m)
	m.shell.compiles = testCompiles(t)

	// typed in Ask: it is MQL, so it runs as MQL right away
	m.dockFocus = true
	m.agent.input = "packages { name }"
	drive(m, m.send())
	assert.Equal(t, []string{"packages { name }"}, *ran)
	text := dockText(m)
	assert.Contains(t, text, "⏺ packages { name }\n  ⎿  12 packages · name · Details ›")
	assert.Contains(t, text, "     pkg00\n     pkg01\n\n", "a preview of the result; the rest is in the details")
	assert.NotContains(t, text, "pkg02")
	assert.Contains(t, text, "ran as MQL · ask instead")

	// what the agent did, as tool calls, then a query of its own
	for i, c := range []struct {
		title  string
		status acp.ToolCallStatus
	}{
		{"cnspec: query", acp.ToolCallStatusFailed},
		{"cnspec: search", acp.ToolCallStatusCompleted},
		{"cnspec: scan", acp.ToolCallStatusCompleted},
	} {
		m.agent.update(acp.SessionUpdate{ToolCall: &acp.SessionUpdateToolCall{
			ToolCallId: acp.ToolCallId(string(rune('a' + i))), Title: c.title, Status: c.status}})
	}
	m.agent.notify("The user connected to Local system; query it with the query tool.")
	m.agent.update(acp.SessionUpdate{ToolCall: &acp.SessionUpdateToolCall{ToolCallId: "d", Title: "cnspec: query", Status: acp.ToolCallStatusCompleted}})
	out, err := agentQuery(t, m, `{"mql":"users.where(name == \"root\") { name shell }"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "/bin/bash")

	text = dockText(m)
	for _, plumbing := range []string{"cnspec: ", "✗", "✓", "connect a target first", "cnspec told", "connected to"} {
		assert.NotContains(t, text, plumbing)
	}
	assert.Contains(t, text, "⏺ looked up what cnspec can scan, opened a form ›")
	assert.Contains(t, text, "ran users.where(name == \"root\") { name shell }\n  ⎿  1 user · name, shell")
	assert.Regexp(t, `root +/bin/bash`, text)

	// the details are a tap away
	m.agent.expanded = true
	for i, e := range m.agent.entries {
		if e.kind == chatTool && strings.Contains(e.text, "search") {
			drive(m, tap(t, m, "open:"+itoa(i-1)))
			break
		}
	}
	assert.Contains(t, dockText(m), "cnspec: search · done")
}

var (
	itoa          = strconv.Itoa
	errPermission = errors.New("open /etc/shadow: permission denied")
)

// MQL typed to ask runs as MQL; a sentence goes to the agent.
func TestIsMQL(t *testing.T) {
	m := newModel(forms.Catalog(forms.Embedded()), Options{})
	m.shell.compiles = testCompiles(t)
	for _, s := range []string{"packages { name }", `users.where(name == "root")`, "users { name shell }"} {
		assert.True(t, m.isMQL(s), s)
	}
	for _, s := range []string{"which packages are outdated?", "list users", "users", "packages {", "what does users.where(name == \"root\") return?", "scan my cluster"} {
		assert.False(t, m.isMQL(s), s)
	}
}

// "ask instead" sends what ran as MQL to the agent.
func TestAskInstead(t *testing.T) {
	m, fake := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	fakeShell(t, m)
	m.shell.compiles = testCompiles(t)
	m.dockFocus = true
	m.agent.input = "users { name }"
	drive(m, m.send())
	require.Empty(t, fake.prompts)
	pump(t, m, tap(t, m, "ask-instead:"+itoa(len(m.agent.entries)-1)))
	require.Len(t, fake.prompts, 1)
	assert.True(t, strings.HasSuffix(fake.prompts[0], "users { name }"))
}

// A query that needs root on this computer offers to connect again with
// sudo, through the form.
func TestReconnectWithSudo(t *testing.T) {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	fakeShell(t, m)
	drive(m, m.query(pendingQuery{src: "users"}))
	m.queryDone(queryDoneMsg{pendingQuery: pendingQuery{src: "shadow", entry: -1, local: true}, err: errPermission})
	assert.Contains(t, dockText(m), "this query needs root · Reconnect with sudo")
	m.agent.expanded = true
	cmd := tap(t, m, "sudo")
	require.NotNil(t, cmd)
	msg, ok := cmd().(openFormMsg)
	require.True(t, ok)
	assert.Equal(t, "local", msg.conn.Name)
	assert.Equal(t, "true", msg.values["sudo"])
}

// The user running an agent's query again is asked like the first time, and so
// is a run of that run.
func TestRerunOfAgentQueryAsks(t *testing.T) {
	m, _ := agentModel(t)
	ran := fakeShell(t, m)
	m.agent.entries = append(m.agent.entries, chatEntry{kind: chatMQL, text: `command("id").stdout`, byAgent: true})
	for range 2 {
		m.openDetails(m.agent.base + len(m.agent.entries) - 1)
		require.NotNil(t, m.details)
		drive(m, m.detailsAct("details-rerun"))
		require.NotNil(t, m.agent.asking(), "asks before it runs")
		assert.Contains(t, m.agent.asking().detail, `command("id").stdout`)
		drive(m, m.answerAsk(false))
		assert.Empty(t, *ran)
		for len(m.agent.entries) > 0 && m.agent.entries[len(m.agent.entries)-1].kind != chatMQL {
			m.agent.entries = m.agent.entries[:len(m.agent.entries)-1]
		}
	}

	drive(m, m.query(pendingQuery{src: `command("id").stdout`}))
	assert.Nil(t, m.agent.asking(), "the user's own query runs at once")
	assert.Len(t, *ran, 1)
}

// When cnspec cannot tell what an agent's query runs, the query does not run,
// even if it would compile the next time.
func TestAgentQueryStopsWhenTheCheckFails(t *testing.T) {
	compiles, ran := 0, 0
	sess := mqlshell.NewTestSession("box", nil,
		func(string) (*llx.CodeBundle, error) {
			compiles++
			if compiles == 1 {
				return nil, errors.New("schema not loaded yet")
			}
			return &llx.CodeBundle{}, nil
		},
		func(context.Context, *llx.CodeBundle) (any, error) { ran++; return nil, nil })
	m, _ := agentModel(t)
	msg := m.runOnly(pendingQuery{src: "x", agent: true, byAgent: true}, &connection{session: sess})()
	done, ok := msg.(queryDoneMsg)
	require.True(t, ok)
	assert.ErrorContains(t, done.err, "schema not loaded yet")
	assert.Zero(t, ran)
}

func TestQueryModes(t *testing.T) {
	const get, run = `http.get("https://a.example").body`, `powershell("Get-Process").stdout`
	ask := func(m *model, src string) chan queryReply {
		reply := make(chan queryReply, 1)
		drive(m, m.query(pendingQuery{agent: true, src: src, reply: reply}))
		return reply
	}
	setup := func(t *testing.T) (*model, *[]string) {
		m, _ := agentModel(t)
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
		return m, fakeShell(t, m)
	}

	t.Run("auto is the default", func(t *testing.T) {
		m, ran := setup(t)
		assert.Contains(t, ansi.Strip(m.View()), "auto mode")
		ask(m, get)
		assert.Nil(t, m.agent.asking(), "the network needs no approval")
		assert.Equal(t, []string{get}, *ran)
		ask(m, run)
		require.NotNil(t, m.agent.asking(), "a script does")
		assert.Len(t, *ran, 1)
	})

	t.Run("approve asks for the network too", func(t *testing.T) {
		m, ran := setup(t)
		runLine(m, "/mode approve")
		assert.Contains(t, ansi.Strip(m.View()), "approve mode")
		ask(m, `users { name }`)
		assert.Nil(t, m.agent.asking(), "reading the target needs no approval")
		require.Len(t, *ran, 1)

		reply := ask(m, get)
		require.NotNil(t, m.agent.asking())
		assert.Len(t, *ran, 1)
		view := ansi.Strip(m.View())
		assert.Contains(t, view, "The agent's query contacts the network (http.get). Run it?")
		assert.Contains(t, view, get)
		m.Update(key("esc"))
		assert.EqualError(t, (<-reply).err, "the user denied this query: it uses http.get, which contacts the network")
		assert.Len(t, *ran, 1)

		reply = ask(m, get)
		m.View() // the whole query was on screen
		later()
		m.Update(key("left"))
		_, cmd := m.Update(key("enter"))
		drive(m, cmd)
		require.NoError(t, (<-reply).err)
		assert.Equal(t, get, (*ran)[1])

		ask(m, `command("id").stdout == http.get("https://a.example").body`)
		assert.Contains(t, m.agent.asking().title, "runs commands on This computer and contacts the network (command, http.get)")
		m.Update(key("esc"))

		drive(m, m.query(pendingQuery{src: get})) // typed by the user
		assert.Nil(t, m.agent.asking())
		assert.Len(t, *ran, 3)
	})

	t.Run("switching", func(t *testing.T) {
		m, ran := setup(t)
		tap(t, m, "switch-mode")
		assert.Equal(t, mqlshell.ModeApprove, m.mode())
		ask(m, get)
		require.NotNil(t, m.agent.asking())
		m.setMode(mqlshell.ModeAuto)
		assert.NotNil(t, m.agent.asking(), "what waits keeps waiting")
		assert.Empty(t, *ran)
		m.Update(key("esc"))

		runLine(m, "/mode approve")
		runLine(m, "/mode nope")
		assert.Equal(t, mqlshell.ModeApprove, m.mode(), "an unknown mode changes nothing")
		assert.Contains(t, dockText(m), `the mode is auto or approve, not "nope"`)
		tap(t, m, "switch-mode")
		assert.Equal(t, mqlshell.ModeAuto, m.mode())
	})
}
