// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
)

// The agent reads a file only after the user allowed it, once per file and
// conversation.
func TestAllowRead(t *testing.T) {
	m, _, _ := agentSession(t)
	ask := func(path string) chan error {
		reply := make(chan error, 1)
		m.Update(readFileMsg{file: agent.FileRef{Path: path, Size: 22 << 10}, reply: reply})
		return reply
	}
	answer := func(yes bool) {
		m.askView(100, 40)
		later()
		m.answerAsk(yes)
	}

	reply := ask("/home/me/rules.xlsx")
	assert.Empty(t, reply, "it waits")
	k := m.agent.asking()
	require.NotNil(t, k)
	assert.Equal(t, "Let the agent read /home/me/rules.xlsx (22 KB)?", k.title)
	assert.Contains(t, k.detail, "goes to "+m.agent.current().Name)
	assert.False(t, k.onYes)
	answer(false)
	assert.ErrorIs(t, <-reply, errReadDenied)

	reply = ask("/home/me/rules.xlsx")
	answer(true)
	assert.NoError(t, <-reply)
	assert.NoError(t, <-ask("/home/me/rules.xlsx"), "the next page")
	assert.Nil(t, m.agent.asking())

	reply = ask("/home/me/other.xlsx")
	require.NotNil(t, m.agent.asking(), "another file is another question")
	m.dropAsks(true)
	assert.ErrorIs(t, <-reply, errReadDenied, "the session ended")

	m.agent.reset()
	ask("/home/me/rules.xlsx")
	assert.NotNil(t, m.agent.asking(), "a new conversation asks again")
}

func TestAskReadsNoFile(t *testing.T) {
	r := &asker{m: newModel(nil, Options{})}
	reply := make(chan error, 1)
	r.handle(readFileMsg{file: agent.FileRef{Path: "/x.csv"}, reply: reply})
	assert.ErrorContains(t, <-reply, "no user")
}
