// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
	"go.mondoo.com/cnspec/internal/bundle"
	"go.mondoo.com/cnspec/internal/checkdraft"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers-sdk/v1/mqlr/lrcore"
)

func testDraft(title string) draft {
	return draft{
		Draft: checkdraft.Draft{Title: title, Desc: "Why it matters.", MQL: `users.all(uid >= 0)`,
			Filter: `asset.family.contains("linux")`, Impact: 70, Provider: "os"},
		run: agent.DraftRun{Target: "ubuntu-box", Result: "pass"},
	}
}

// send delivers a message and all that follows from it.
func send(m *model, msg tea.Msg) {
	_, cmd := m.Update(msg)
	drive(m, cmd)
}

func addTestDraft(m *model, d draft) { send(m, draftMsg{draft: d, reply: make(chan error, 1)}) }

// answerPolicy answers the question about the policy after it was on screen.
func answerPolicy(t *testing.T, m *model, yes bool) {
	t.Helper()
	require.NotNil(t, m.agent.asking())
	m.askView(100, 60)
	later()
	drive(m, m.answerAsk(yes))
}

// The draft is a file the user sees beside the chat, with one card in it. Only
// Save writes it, and it writes what was shown.
func TestDraftReview(t *testing.T) {
	t.Chdir(t.TempDir())
	dir, err := os.Getwd()
	require.NoError(t, err)
	dir, err = filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	m, fake, _ := agentSession(t)
	send(m, tea.WindowSizeMsg{Width: 160, Height: 60})
	m.agent.busy = true // what the agent is told waits in queued
	file := filepath.Join(dir, draftsFile)

	addTestDraft(m, testDraft("One"))
	untried := testDraft("Two")
	untried.run.Result = ""
	untried.MQL = `command("id").stdout != ""`
	addTestDraft(m, untried)
	fixed := testDraft("One")
	fixed.MQL = `users.all(uid >= 1)`
	addTestDraft(m, fixed)
	require.Len(t, m.agent.offers, 1)
	assert.Contains(t, m.agent.offers[0].label, "2 new checks", "the corrected one replaced the first")
	assert.Nil(t, m.agent.asking(), "nothing asks by itself")
	chat := dockText(m)
	assert.Equal(t, 1, strings.Count(chat, "Policy draft"), "one card")
	assert.Contains(t, chat, "New checks on ubuntu-box: 1 pass, 0 fail, 1 without a result")
	assert.Contains(t, chat, "Lint: no problems")
	assert.NotContains(t, chat, "users.all", "the chat has the summary only")
	assert.Contains(t, screenText(m), "users.all(uid >= 1)", "the file is beside it")
	assert.NotContains(t, screenText(m), "users.all(uid >= 0)")
	assert.False(t, m.paneFocus, "the user keeps the focus")

	openOffer(t, m)
	require.Len(t, m.agent.asks, 1)
	k := m.agent.asking()
	assert.Contains(t, k.title, file+" (a new file)")
	assert.Contains(t, k.detail, "run commands:\n  - Two")
	assert.Contains(t, k.detail, "without a result, so nobody saw them work:\n  - Two")
	assert.NotContains(t, k.detail, "users.all")
	assert.Contains(t, screenText(m), "users.all(uid >= 1)")
	assert.Contains(t, screenText(m), "beside this")
	assert.NoFileExists(t, file)

	// what changes during the question is for the next one
	addTestDraft(m, testDraft("Three"))
	answerPolicy(t, m, false)
	assert.NoFileExists(t, file)
	assert.Contains(t, strings.Join(m.agent.queued, " "), "did not save")
	assert.Len(t, m.agent.drafts.waiting, 3, "no keeps the draft")
	assert.Contains(t, m.agent.offers[0].label, "3 new checks")
	reply := make(chan error, 1)
	send(m, dropMsg{titles: []string{"Four"}, reply: reply})
	require.ErrorContains(t, <-reply, `"Four"`)
	send(m, dropMsg{titles: []string{"Two"}, reply: reply})
	require.NoError(t, <-reply)

	m.agent.queued = nil
	openOffer(t, m)
	shown := m.agent.entry(m.agent.drafts.card).pol.text
	answerPolicy(t, m, true)
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, shown, string(data))
	b, err := bundle.ParseYaml(data)
	require.NoError(t, err)
	assert.Len(t, bundle.QueryUIDs(b), 2)
	told := strings.Join(m.agent.queued, " ")
	assert.Contains(t, told, "saved the policy cnspec-checks: 2 new checks")
	assert.NotContains(t, told, dir, "the agent does not need the path")
	assert.Len(t, fake.prompts, 1)
	assert.Contains(t, dockText(m), "Policy saved")
	assert.NotContains(t, dockText(m), "Policy draft")

	// the file is a policy the tools know now
	urls, err := m.agent.host.bundles([]string{"cnspec-checks"})
	require.NoError(t, err)
	assert.Equal(t, []string{file}, urls)

	// the next draft adds to it: a card of its own, and marks in the file
	addTestDraft(m, testDraft("Five"))
	chat = dockText(m)
	assert.Contains(t, chat, "Policy saved")
	assert.Contains(t, chat, "1 new check · added to the 2 checks in the file")
	var added, old int
	for _, l := range strings.Split(screenText(m), "\n") {
		if _, body, ok := strings.Cut(l, "││"); ok && strings.HasPrefix(strings.TrimLeft(body, " ▌"), "+ ") {
			added++
		} else if strings.Contains(l, "uid: one") {
			old++
		}
	}
	assert.Greater(t, added, 5)
	assert.Equal(t, 1, old)
}

// The agent asks to save in the user's words, and hears why it cannot.
func TestSavePolicy(t *testing.T) {
	t.Chdir(t.TempDir())
	m, _, _ := agentSession(t)
	m.agent.busy = true
	save := func(file string, titles ...string) error {
		reply := make(chan error, 1)
		send(m, savePolicyMsg{req: agent.SaveRequest{File: file, Titles: titles}, reply: reply})
		return <-reply
	}
	assert.ErrorContains(t, save(""), "no checks to save yet")

	for _, title := range []string{"One", "Two", "Three"} {
		d := testDraft(title)
		if title == "Two" {
			d.run.Result = "fail"
		}
		addTestDraft(m, d)
	}
	assert.ErrorContains(t, save("team", "Four"), `"Four"`)
	assert.ErrorContains(t, save("deployment.yaml"), ".mql.yaml")
	assert.ErrorContains(t, save("nope/team.mql.yaml"), "directory nope does not exist")
	assert.Nil(t, m.agent.asking())
	assert.Len(t, m.agent.drafts.waiting, 3, "an error keeps them")

	require.NoError(t, save("team.mql.yaml", "One", "Two"))
	require.Len(t, m.agent.asks, 1)
	assert.ErrorContains(t, save("team.mql.yaml"), "wait for the answer")
	k := m.agent.asking()
	assert.Contains(t, k.title, "team.mql.yaml (a new file)")
	assert.Contains(t, k.detail, "2 new checks\nNew checks on ubuntu-box: 1 pass, 1 fail\nLint: no problems")
	answerPolicy(t, m, true)
	b := savedBundle(t, "team.mql.yaml")
	assert.Len(t, bundle.QueryUIDs(b), 2)
	assert.Contains(t, m.agent.offers[len(m.agent.offers)-1].label, "1 new check", "Three still waits")

	// it goes to the same file, unless that changed since the question
	require.NoError(t, save(""))
	assert.Contains(t, m.agent.asking().title, "team.mql.yaml, which exists")
	data, err := os.ReadFile("team.mql.yaml")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile("team.mql.yaml", append([]byte("# mine\n"), append(data, "# last\n"...)...), 0o600))
	answerPolicy(t, m, true)
	assert.Contains(t, dockText(m), "could not save the policy: team.mql.yaml changed")
	require.NoError(t, save(""))
	assert.Contains(t, m.agent.asking().detail, "Comments in the file that saving removes:\n  - # last", "the formatter keeps the other one")
	answerPolicy(t, m, true)
	assert.Len(t, bundle.QueryUIDs(savedBundle(t, "team.mql.yaml")), 3)
	data, err = os.ReadFile("team.mql.yaml")
	require.NoError(t, err)
	assert.Contains(t, string(data), "# mine")

	// lint reads all of the policy: what saving would break goes to the agent
	bad := testDraft("Bad")
	bad.MQL = "users.all(nope == 1)"
	addTestDraft(m, bad)
	assert.Contains(t, dockText(m), "Lint: ")
	assert.ErrorContains(t, save(""), "policy lint finds errors in team.mql.yaml")
	assert.Nil(t, m.agent.asking())
	// a file with problems of its own can still get checks
	require.NoError(t, os.WriteFile("old.mql.yaml", bytes.ReplaceAll(data, []byte("uid >= 0"), []byte("nope >= 0")), 0o600))
	addTestDraft(m, testDraft("Good"))
	require.NoError(t, save("old.mql.yaml", "Good"))
	assert.Contains(t, m.agent.asking().detail, "Lint: no new problems (")
}

func savedBundle(t *testing.T, file string) *bundle.Bundle {
	t.Helper()
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	b, err := bundle.ParseYaml(data)
	require.NoError(t, err)
	return b
}

// Without room beside the chat the policy opens over the question, and only
// goes back to it. The keys never answer by accident.
func TestPolicyOverQuestion(t *testing.T) {
	t.Chdir(t.TempDir())
	m, _, _ := agentSession(t)
	send(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	addTestDraft(m, testDraft("One"))
	assert.Nil(t, m.details, "it does not cover the chat by itself")
	runKey := func(k string) { m.View(); send(m, key(k)) }
	openOffer(t, m)
	later()
	assert.Contains(t, screenText(m), "Show the whole policy")
	assert.NotContains(t, screenText(m), "users.all")
	runKey("v")
	assert.Contains(t, screenText(m), "- uid: ")
	top := m.details.top
	runKey("pgdown")
	assert.Greater(t, m.details.top, top)
	assert.Contains(t, screenText(m), "users.all(uid >= 0)")
	runKey("tab")
	assert.False(t, m.agent.asking().onYes)
	runKey("enter")
	assert.NotNil(t, m.agent.asking(), "back to the question")
	assert.Contains(t, screenText(m), "Save the policy to")
	runKey("v")
	runKey("esc")
	require.NotNil(t, m.agent.asking())
	runKey("tab")
	runKey("enter")
	assert.Nil(t, m.agent.asking())
	assert.FileExists(t, draftsFile)
	assert.Contains(t, screenText(m), "Policy saved", "the chat is back")
}

// The pane follows the agent until the user moves in the file, and stays closed
// once they closed it.
func TestPolicyPane(t *testing.T) {
	t.Chdir(t.TempDir())
	m, _, _ := agentSession(t)
	send(m, tea.WindowSizeMsg{Width: 160, Height: 24})
	for _, title := range []string{"One", "Two", "Three", "Four"} {
		addTestDraft(m, testDraft(title))
		assert.Contains(t, screenText(m), "title: "+title)
	}
	m.focusPane(true)
	send(m, key("home"))
	addTestDraft(m, testDraft("Five"))
	assert.NotContains(t, screenText(m), "title: Five")
	assert.Contains(t, screenText(m), "uid: cnspec-checks")

	var copiedText string
	m.copyText = func(s string) { copiedText = s }
	send(m, key("c"))
	assert.Contains(t, copiedText, "title: Five")
	send(m, key("s"))
	require.NotNil(t, m.agent.asking())
	answerPolicy(t, m, false)

	m.closeDetails()
	addTestDraft(m, testDraft("Six"))
	assert.Nil(t, m.details)
	runLine(m, "/save") // the question is about it
	assert.NotNil(t, m.details)
	m.agent.reset()
	assert.Zero(t, m.agent.drafts.waiting)
	assert.False(t, m.agent.drafts.asking)
}

func TestSaveCommand(t *testing.T) {
	m, _ := cliModel(t)
	t.Chdir(t.TempDir())
	runLine(m, "/save")
	assert.Contains(t, dockText(m), "no checks to save yet")

	// a file it cannot write to keeps the check for another try
	require.NoError(t, os.Mkdir("taken.mql.yaml", 0o700))
	addTestDraft(m, testDraft("One"))
	runLine(m, "/save taken")
	assert.Nil(t, m.agent.asking())
	assert.Contains(t, dockText(m), "not a regular file")
	require.Len(t, m.agent.drafts.waiting, 1)

	runLine(m, "/save Team")
	assert.Contains(t, m.agent.asking().title, "Team.mql.yaml")
	answerPolicy(t, m, true)
	assert.FileExists(t, "Team.mql.yaml")

	// the offer scans the current target with that file only
	var started command
	for _, o := range m.agent.offers {
		if o.kind == "saved" {
			started = o.open(m)().(startScanMsg).cmd
		}
	}
	argv := strings.Join(started.argv(), " ")
	assert.True(t, strings.HasPrefix(argv, "scan local --policy-bundle "), argv)
	assert.True(t, strings.HasSuffix(argv, "Team.mql.yaml"), argv)
}

// A draft's filter runs first and the check only where it is true, both under
// the rules of the agent's queries.
func TestDraftRuns(t *testing.T) {
	m, _ := cliModel(t)
	lr, err := lrcore.Resolve("../mqlshell/testdata/shell.lr", os.ReadFile)
	require.NoError(t, err)
	schema, err := lrcore.Schema(lr)
	require.NoError(t, err)
	var ran []string
	m.shell.connect = func(command) (*mqlshell.Session, error) {
		return mqlshell.NewTestSession("ubuntu-box", schema,
			func(src string) (*llx.CodeBundle, error) {
				return mqlc.Compile(src, nil, mqlc.NewConfig(schema, mql.DefaultFeatures))
			},
			func(_ context.Context, b *llx.CodeBundle) (any, error) {
				if strings.HasPrefix(b.Source, "asset {") {
					return map[string]any{"platform": "ubuntu"}, nil // cnspec's own
				}
				ran = append(ran, b.Source)
				switch b.Source {
				case `users.length > 2`:
					return nil, llx.NotApplicable(errors.New("no running system"))
				case `users.length > 3`:
					return nil, errors.New("broken")
				}
				return !strings.Contains(b.Source, "windows"), nil
			}), nil
	}
	try := func(mql, filter string) (agent.DraftRun, error) {
		ran = nil
		msgs := make(chan tea.Msg, 8)
		m.agent.host.send = func(msg tea.Msg) { msgs <- msg }
		type res struct {
			run agent.DraftRun
			err error
		}
		done := make(chan res, 1)
		go func() {
			run, err := m.agent.host.Draft(context.Background(), checkdraft.Draft{Title: mql, MQL: mql, Filter: filter})
			done <- res{run, err}
		}()
		for {
			select {
			case msg := <-msgs:
				_, cmd := m.Update(msg)
				drive(m, cmd)
				if m.agent.asking() != nil {
					later()
					m.answerAsk(false) // the user denies what needs approval
				}
			case r := <-done:
				return r.run, r.err
			}
		}
	}

	const linux, windows = `asset.family.contains("linux")`, `asset.family.contains("windows")`
	run, err := try(`users.length > 0`, linux)
	require.NoError(t, err)
	assert.Equal(t, "pass", run.Result)
	assert.Equal(t, m.targetName(), run.Target)
	assert.Contains(t, ran, linux)
	assert.Contains(t, ran, `users.length > 0`)
	assert.Contains(t, dockText(m), "tried users.length > 0 · passes", "its title, which is the MQL here")
	assert.NotContains(t, dockText(m), "asset.family", "only the check shows in the chat")

	run, err = try(`users.length > 1`, windows)
	require.NoError(t, err)
	assert.Empty(t, run.Result)
	assert.NotContains(t, ran, `users.length > 1`, "a scan would not run it here")
	assert.Len(t, m.agent.drafts.waiting, 2)

	// the target lacks the data: the check stays, without a result
	run, err = try(`users.length > 2`, linux)
	require.NoError(t, err)
	assert.Equal(t, "error", run.Result)
	assert.Contains(t, run.Out, "no running system")
	require.Len(t, m.agent.drafts.waiting, 3)
	assert.False(t, m.agent.drafts.waiting[2].tried())
	_, err = try(`users.length > 3`, linux)
	assert.ErrorContains(t, err, "broken", "any other error is for the agent to fix")

	for _, c := range [][2]string{{`command("id").stdout == ""`, linux}, {`users.length > 0`, `command("id").stdout == ""`}} {
		_, err = try(c[0], c[1])
		assert.ErrorContains(t, err, "the user denied")
		assert.NotContains(t, strings.Join(ran, " "), "command")
	}
	assert.Len(t, m.agent.drafts.waiting, 3, "no offer for a check that could not be tried")
}

func TestAskRecordsDrafts(t *testing.T) {
	d := testDraft("One")
	out, _, _ := testAsk(t, AskOptions{Request: "write a check"},
		func(_ context.Context, _ toolCaller, send func(acp.SessionUpdate)) acp.StopReason {
			send(say("done"))
			return acp.StopReasonEndTurn
		})
	assert.NotContains(t, out, "check_drafts", "left out without one")

	t.Chdir(t.TempDir())
	r := &asker{m: newModel(nil, Options{})}
	r.handle(draftMsg{draft: d, reply: make(chan error, 1)})
	require.Len(t, r.t.CheckDrafts, 1)
	b, err := json.Marshal(r.t.CheckDrafts[0])
	require.NoError(t, err)
	assert.JSONEq(t, `{"title":"One","desc":"Why it matters.","mql":"users.all(uid \u003e= 0)","filter":"asset.family.contains(\"linux\")",
		"impact":70,"run":{"target":"ubuntu-box","result":"pass"}}`, string(b))
	for _, tl := range r.record([]agent.Tool{{Name: "save_policy", Info: agent.Info{Unattended: func(string) string { return "nobody" }},
		Call: func(context.Context, json.RawMessage) (string, error) {
			reply := make(chan error, 1)
			r.handle(savePolicyMsg{reply: reply})
			return "asked", <-reply
		}}}) {
		out, err := tl.Call(t.Context(), json.RawMessage("{}"))
		require.NoError(t, err)
		assert.Equal(t, "nobody", out)
	}
	files, _ := os.ReadDir(".")
	assert.Empty(t, files)
}

// Synthetic: commands in each place a scan runs MQL from, and a check of a
// provider that is not installed.
const commandsFixture = `
policies:
  - uid: acme
    name: Acme
    version: 1.0.0
    groups:
      - title: Plain
        checks:
          - uid: acme-plain
          - uid: acme-mql
          - uid: acme-filter
          - uid: acme-variant
          - uid: acme-prop
          - uid: acme-unknown
      - title: Gated
        filters: command("id").stdout != ""
        checks:
          - uid: acme-group
queries:
  - uid: acme-plain
    title: Plain
    props:
      - uid: least
        mql: "1"
    mql: users.length > props.least
  - uid: acme-mql
    title: Mql
    mql: command("id").stdout != ""
  - uid: acme-filter
    title: Filter
    filters: command("id").stdout != ""
    mql: users.length > 0
  - uid: acme-variant
    title: Variant
    variants:
      - uid: acme-variant-a
  - uid: acme-variant-a
    mql: command("id").stdout != ""
  - uid: acme-prop
    title: Prop
    props:
      - uid: name
        mql: command("id").stdout
    mql: users.any(name == props.name)
  - uid: acme-unknown
    title: Unknown
    mql: notaresource.all(x == 1)
  - uid: acme-group
    title: Group
    mql: users.length > 0
`

// The question names each check that runs commands, wherever it does.
func TestCommandsInQuestion(t *testing.T) {
	src, err := policy.BundleFromYAML([]byte(commandsFixture))
	require.NoError(t, err)
	req := policyRequest{file: filepath.Join(t.TempDir(), "team.mql.yaml")}
	for _, uid := range []string{"plain", "mql", "filter", "variant", "prop", "unknown", "group"} {
		c, err := bundle.CopyCheck(src, "acme", "acme-"+uid)
		require.NoError(t, err)
		req.copies = append(req.copies, copied{CopiedCheck: c})
	}
	safe, filtered := testDraft("Safe"), testDraft("Draft")
	safe.MQL, safe.Filter = "users.length > 0", "packages.length > 0"
	filtered.MQL, filtered.Filter = safe.MQL, `command("id").stdout != ""`
	req.drafts = []draft{safe, filtered}

	lr, err := lrcore.Resolve("../mqlshell/testdata/shell.lr", os.ReadFile)
	require.NoError(t, err)
	schema, err := lrcore.Schema(lr)
	require.NoError(t, err)
	v := makePolicy(schema, req)
	require.NoError(t, v.err)
	assert.Equal(t, []string{"Draft", "Mql (shipped)", "Filter (shipped)", "Variant (shipped)", "Prop (shipped)", "Group (shipped)"}, v.commands)
	assert.Equal(t, []string{"Unknown (shipped)"}, v.unread)
	assert.Contains(t, v.question(), "may run commands:\n  - Unknown (shipped)")
}

// The agent is told the uid the policy has, not the one its file's name gives.
func TestSaveToNamedPolicy(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.WriteFile("hardening.mql.yaml", []byte("policies:\n  - uid: acme-baseline\n    name: Acme\n    version: 1.0.0\n"), 0o600))
	m, _, _ := agentSession(t)
	m.agent.busy = true
	addTestDraft(m, testDraft("One"))
	reply := make(chan error, 1)
	send(m, savePolicyMsg{req: agent.SaveRequest{File: "hardening.mql.yaml"}, reply: reply})
	require.NoError(t, <-reply)
	answerPolicy(t, m, true)
	assert.Contains(t, strings.Join(m.agent.queued, " "), "saved the policy acme-baseline:")
	urls, err := m.agent.host.bundles([]string{"acme-baseline"})
	require.NoError(t, err)
	assert.Len(t, urls, 1)
}
