// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/bundle"
	"go.mondoo.com/cnspec/internal/document"
	"go.mondoo.com/cnspec/internal/requirements"
)

// From a list to a policy whose checks name their requirements, and a coverage
// file that names the checks.
func TestRequirementsCoverage(t *testing.T) {
	t.Chdir(t.TempDir())
	m, _, _ := agentSession(t)
	m.agent.busy = true // what the agent is told waits in queued
	answer := func(yes bool) {
		require.NotNil(t, m.agent.asking())
		m.askView(100, 60)
		later()
		m.answerAsk(yes)
	}
	offer := func(title string, ids ...string) {
		d := testDraft(title)
		d.Requirements = ids
		m.Update(draftMsg{draft: d, reply: make(chan error, 1)})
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
	assert.Contains(t, m.agent.asking().detail, "Requirements A-1, A-2")
	answer(true)
	assert.Equal(t, 2, list.Counts().By[requirements.Saved])
	b, err := bundle.LoadFile("team.mql.yaml")
	require.NoError(t, err)
	assert.Equal(t, "A-1, A-2", b.Policies[0].Groups[0].Checks[0].Tags[bundle.RequirementsTag])
	assert.Contains(t, m.agent.queued[len(m.agent.queued)-1], "3 requirements: 2 by new checks, 1 open")

	offer("Three", "A-3")
	runLine(m, "/save team")
	answer(false)
	assert.Equal(t, 1, list.Counts().By[requirements.Open], "not saved is open")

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

func TestAskSavesNoCoverage(t *testing.T) {
	r := &asker{m: newModel(nil, Options{})}
	reply := make(chan error, 1)
	r.handle(saveCoverageMsg{reply: reply})
	assert.ErrorContains(t, <-reply, "no user")
}
