// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"encoding/json"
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

// The user sees all of a check before it is written, and only Save writes it.
func TestDraftReview(t *testing.T) {
	t.Chdir(t.TempDir())
	dir, err := os.Getwd()
	require.NoError(t, err)
	dir, err = filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	m, fake, _ := agentSession(t)
	m.agent.busy = true // what the agent is told waits in queued
	file := filepath.Join(dir, draftsFile)

	m.Update(draftMsg{draft: testDraft("One"), reply: make(chan error, 1)})
	untried := testDraft("Two")
	untried.run.Result = ""
	m.Update(draftMsg{draft: untried, reply: make(chan error, 1)})
	fixed := testDraft("One")
	fixed.MQL = `users.all(uid >= 1)`
	m.Update(draftMsg{draft: fixed, reply: make(chan error, 1)})
	require.Len(t, m.agent.offers, 1)
	assert.Contains(t, m.agent.offers[0].label, "2 checks", "the corrected one replaced the first")
	assert.Nil(t, m.agent.asking(), "nothing opens by itself")

	openOffer(t, m)
	require.Len(t, m.agent.asks, 2, "the one that did not run has its own question")
	k := m.agent.asking()
	assert.Contains(t, k.title, file)
	for _, s := range []string{"One", "Why it matters.", "users.all(uid >= 1)", `asset.family.contains("linux")`, "Impact 70", "Passes on ubuntu-box"} {
		assert.Contains(t, k.detail, s)
	}
	assert.NoFileExists(t, file)
	m.askView(100, 40) // on screen to its end
	later()
	m.answerAsk(true)
	b, err := bundle.LoadFile(file)
	require.NoError(t, err)
	assert.Len(t, bundle.QueryUIDs(b), 1)
	assert.Empty(t, m.agent.queued, "the agent hears once, after the last one")

	assert.Contains(t, m.agent.asking().detail, "Not tried")
	assert.NotContains(t, m.agent.asking().title, "new file", "the first answer wrote it")
	later()
	m.answerAsk(false)
	b, err = bundle.LoadFile(file)
	require.NoError(t, err)
	assert.Len(t, bundle.QueryUIDs(b), 1)
	told := strings.Join(m.agent.queued, " ")
	assert.Contains(t, told, "saved to the policy cnspec-checks: One")
	assert.Contains(t, told, "did not save: Two")
	assert.NotContains(t, told, dir, "the agent does not need the path")
	assert.Len(t, fake.prompts, 1)

	// the file is a policy the tools know now
	urls, err := m.agent.host.bundles([]string{"cnspec-checks"})
	require.NoError(t, err)
	assert.Equal(t, []string{file}, urls)
	pb, err := m.agent.host.PolicyBundle(t.Context(), agent.PolicyRef{UID: "cnspec-checks", URL: file})
	require.NoError(t, err)
	assert.Equal(t, "cnspec-checks", pb.Policies[0].Uid)
	assert.Nil(t, m.agent.asking())
}

// The agent asks to save in the user's words. One question covers the checks
// that ran, and the file is only written after Save.
func TestSavePolicy(t *testing.T) {
	t.Chdir(t.TempDir())
	m, _, _ := agentSession(t)
	m.agent.busy = true
	save := func(file string, titles ...string) error {
		reply := make(chan error, 1)
		m.Update(savePolicyMsg{file: file, titles: titles, reply: reply})
		return <-reply
	}
	assert.ErrorContains(t, save(""), "no checks to save yet")

	for _, title := range []string{"One", "Two", "Three"} {
		d := testDraft(title)
		if title == "Two" {
			d.run.Result = "fail"
		}
		m.addDraft(d)
	}
	assert.ErrorContains(t, save("team", "Four"), `"Four"`)
	assert.ErrorContains(t, save("deployment.yaml"), ".mql.yaml")
	assert.ErrorContains(t, save("nope/team.mql.yaml"), "directory nope does not exist")
	assert.Nil(t, m.agent.asking())
	assert.Len(t, m.agent.drafts.waiting, 3, "an error keeps them")

	require.NoError(t, save("team.mql.yaml", "One", "Two"))
	require.Len(t, m.agent.asks, 1)
	k := m.agent.asking()
	assert.Contains(t, k.title, "these 2 checks")
	assert.Contains(t, k.title, "team.mql.yaml (a new file)")
	assert.Contains(t, k.detail, "1. One: pass\n2. Two: fail\n")
	assert.Equal(t, 2, strings.Count(k.detail, "users.all(uid >= 0)"), "each is there in full")
	assert.Contains(t, m.agent.offers[0].label, "the check", "Three still waits")

	// Save counts only once the end was on screen; page down skips no line
	later()
	m.askView(100, 8)
	m.answerAsk(true)
	require.NotNil(t, m.agent.asking())
	assert.NoFileExists(t, "team.mql.yaml")
	seen := ""
	for range 20 {
		lines, _ := m.askView(100, 8)
		seen += strings.Join(lines, "\n")
		m.askKey(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	for _, l := range strings.Split(k.detail, "\n") {
		assert.Contains(t, seen, l)
	}
	m.answerAsk(true)
	b, err := bundle.LoadFile("team.mql.yaml")
	require.NoError(t, err)
	assert.Len(t, bundle.QueryUIDs(b), 2)
	assert.Contains(t, strings.Join(m.agent.queued, " "), "saved to the policy team: One; Two")

	require.NoError(t, save("team.mql.yaml"))
	assert.Contains(t, m.agent.asking().title, "which exists")
	m.askView(100, 40)
	later()
	m.answerAsk(true)
	b, err = bundle.LoadFile("team.mql.yaml")
	require.NoError(t, err)
	assert.Len(t, bundle.QueryUIDs(b), 3)
}

func TestSaveCommand(t *testing.T) {
	m, _ := cliModel(t)
	t.Chdir(t.TempDir())
	runLine(m, "/save")
	assert.Contains(t, dockText(m), "no checks to save yet")

	// a file it cannot write to keeps the check for another try
	require.NoError(t, os.Mkdir("taken.mql.yaml", 0o700))
	m.addDraft(testDraft("One"))
	runLine(m, "/save taken")
	m.askView(100, 40)
	later()
	m.answerAsk(true)
	assert.Contains(t, dockText(m), "could not save One")
	require.Len(t, m.agent.drafts.waiting, 1)

	runLine(m, "/save Team")
	assert.Contains(t, m.agent.asking().title, "Team.mql.yaml")
	m.askView(100, 40)
	later()
	m.answerAsk(true)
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

	m.addDraft(testDraft("Two"))
	m.agent.reset()
	assert.Empty(t, m.agent.drafts.waiting, "a new conversation starts without the old one's checks")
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
	assert.Contains(t, dockText(m), "users.length > 0")
	assert.NotContains(t, dockText(m), "asset.family", "only the check shows in the chat")

	run, err = try(`users.length > 1`, windows)
	require.NoError(t, err)
	assert.Empty(t, run.Result)
	assert.NotContains(t, ran, `users.length > 1`, "a scan would not run it here")
	assert.Len(t, m.agent.drafts.waiting, 2)

	for _, c := range [][2]string{{`command("id").stdout == ""`, linux}, {`users.length > 0`, `command("id").stdout == ""`}} {
		_, err = try(c[0], c[1])
		assert.ErrorContains(t, err, "the user denied")
		assert.NotContains(t, strings.Join(ran, " "), "command")
	}
	assert.Len(t, m.agent.drafts.waiting, 2, "no offer for a check that could not be tried")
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
