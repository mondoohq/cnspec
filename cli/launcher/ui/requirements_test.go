// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/internal/bundle"
	"go.mondoo.com/cnspec/internal/document"
	"go.mondoo.com/cnspec/internal/requirements"
	"go.mondoo.com/cnspec/policy"
)

// From a list to a policy whose checks name their requirements, and a coverage
// file that names the checks.
func TestRequirementsCoverage(t *testing.T) {
	t.Chdir(t.TempDir())
	m, _, _ := agentSession(t)
	m.agent.busy = true // what the agent is told waits in queued
	answer := func(yes bool) {
		require.NotNil(t, m.agent.asking())
		answerPolicy(t, m, yes)
	}
	offer := func(title string, ids ...string) {
		d := testDraft(title)
		d.Requirements = ids
		addTestDraft(m, d)
	}
	save := func(file string) error {
		reply := make(chan error, 1)
		m.Update(saveCoverageMsg{file: file, reply: reply})
		return <-reply
	}
	list := m.agent.host.Requirements()
	assert.Error(t, save(""), "nothing to save")
	_, err := list.Load("r.csv", &document.Document{Table: true, Rows: []document.Row{
		{Number: 1, Cells: []string{"A-1", "one"}}, {Number: 2, Cells: []string{"A-2", "two"}}, {Number: 3, Cells: []string{"A-3", "three"}}}},
		requirements.Columns{ID: "1", Text: "2"})
	require.NoError(t, err)

	offer("One", "A-1", "A-2")
	assert.Equal(t, 2, list.Counts().By[requirements.Drafted])
	runLine(m, "/save team")
	answer(true)
	assert.Equal(t, 2, list.Counts().By[requirements.Saved])
	b := savedBundle(t, "team.mql.yaml")
	assert.Equal(t, "A-1, A-2", b.Policies[0].Groups[0].Checks[0].Tags[bundle.RequirementsTag])
	assert.Contains(t, m.agent.queued[len(m.agent.queued)-1], "3 requirements: 2 covered by a saved policy, 1 open")

	offer("Three", "A-3")
	runLine(m, "/save team")
	answer(false)
	assert.Equal(t, 1, list.Counts().By[requirements.Drafted], "not saved stays in the draft")
	_, err = m.dropDrafts([]string{"Three"})
	require.NoError(t, err)
	assert.Equal(t, 1, list.Counts().By[requirements.Open])

	// a shipped check for a row is copied into the policy, also without a new one
	shipped, err := bundle.CopyCheck(&policy.Bundle{Policies: []*policy.Policy{{Uid: "linux", Name: "Linux", Groups: []*policy.PolicyGroup{
		{Checks: []*policy.Mquery{{Uid: "linux-no-guest", Title: "No guest", Mql: "users.none(uid == 1)"}}}}}}}, "linux", "linux-no-guest")
	require.NoError(t, err)
	require.NoError(t, list.Set([]string{"A-3"}, requirements.Shipped, []requirements.Check{{UID: "linux-no-guest", Policy: "linux"}}, 90, ""))
	send(m, shippedMsg{checks: []bundle.CopiedCheck{shipped}, reply: make(chan error, 1)})
	assert.Contains(t, dockText(m), "1 shipped check, copied · added to the 1 check in the file")
	runLine(m, "/save")
	answer(true)
	assert.Equal(t, 3, list.Counts().By[requirements.Saved])
	b = savedBundle(t, "team.mql.yaml")
	require.Len(t, b.Policies[0].Groups, 2)
	assert.Equal(t, map[string]string{bundle.RequirementsTag: "A-3", bundle.CopiedFromTag: "linux/linux-no-guest@"}, b.Policies[0].Groups[1].Checks[0].Tags)
	assert.EqualValues(t, 90, b.Policies[0].Groups[1].Checks[0].Impact.Value.Value, "the user's severity")
	assert.Empty(t, m.shippedCopies(), "it is not offered again")

	assert.ErrorContains(t, save("r.txt"), "ends in .csv")
	require.NoError(t, os.WriteFile("r.csv", []byte("mine"), 0o600))
	assert.ErrorContains(t, save("r.csv"), "not a coverage file")
	require.NoError(t, save(""))
	assert.NoFileExists(t, coverageFile)
	answer(false)
	assert.NoFileExists(t, coverageFile)
	runLine(m, "/requirements c.csv")
	answer(true)
	d, err := document.Read("c.csv", "")
	require.NoError(t, err)
	assert.Equal(t, []string{"A-1", "one", "saved", "", "one-check (team.mql.yaml)", "", "r.csv", "1"}, d.Rows[1].Cells)

	m.agent.reset()
	assert.Zero(t, list.Counts().Total, "a new conversation starts over")
}

// The user sees their own requirements, the question and an answer to agree to.
// The agent hears the answer, and the coverage keeps what stays open.
func TestAskAboutRequirements(t *testing.T) {
	m, _, _ := agentSession(t)
	m.agent.busy = true // what the agent is told waits in queued
	list := m.agent.host.Requirements()
	_, err := list.Load("r.csv", &document.Document{Table: true, Rows: []document.Row{
		{Number: 1, Cells: []string{"A-1", "Keep it for 30 days."}}, {Number: 2, Cells: []string{"A-2", "Delete it after 14 days."}}}},
		requirements.Columns{ID: "1", Text: "2"})
	require.NoError(t, err)
	ids := []string{"A-1", "A-2"}
	ask := func() {
		about, err := list.Ask(ids, "Which one holds?", "30 days for production.")
		require.NoError(t, err)
		reply := make(chan error, 1)
		m.Update(askUserMsg{q: agent.Question{IDs: ids, About: about, Text: "Which one holds?", Recommend: "30 days for production."}, reply: reply})
		require.NoError(t, <-reply)
	}
	last := func() string { return m.agent.queued[len(m.agent.queued)-1] }

	ask()
	lines, _ := m.askView(100, 60)
	shown := ansi.Strip(strings.Join(lines, "\n"))
	for _, want := range []string{"A question about A-1, A-2", "A-1: Keep it for 30 days.", "A-2: Delete it after 14 days.", "Which one holds?", "Recommended: 30 days for production."} {
		assert.Contains(t, shown, want)
	}
	assert.Error(t, list.Known(ids), "no check before the answer")
	answerPolicy(t, m, false)
	assert.Contains(t, last(), "left A-1, A-2 open")
	assert.NoError(t, list.Known(ids))
	assert.Equal(t, 2, list.Counts().By[requirements.Open])
	b, err := list.Coverage()
	require.NoError(t, err)
	assert.Contains(t, string(b), "Which one holds?\nRecommended: 30 days for production.")

	ask()
	answerPolicy(t, m, true)
	assert.Contains(t, last(), "agreed to your recommendation for A-1, A-2: 30 days for production.")

	ask()
	m.agent.reset()
	m.agent.queued = nil
	answerPolicy(t, m, true)
	assert.Empty(t, m.agent.queued, "the conversation ended")
}

func TestAskSavesNoCoverage(t *testing.T) {
	r := &asker{m: newModel(nil, Options{})}
	reply := make(chan error, 1)
	r.handle(saveCoverageMsg{reply: reply})
	assert.ErrorContains(t, <-reply, "no user")
}
