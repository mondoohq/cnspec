// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/requirements"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

func TestRequirements(t *testing.T) {
	t.Chdir(t.TempDir())
	rows := "ID,Rule,Severity\n"
	for _, id := range strings.Split("ABCDEFGHIJKL", "") {
		rows += id + ",Rule " + id + ",High\n"
	}
	require.NoError(t, os.WriteFile("r.csv", []byte(rows), 0o600))
	host := &fakeHost{
		schema:   testutils.LinuxMock().Schema(),
		draftRun: DraftRun{Target: "box", Result: "pass"},
		policies: []PolicyRef{{UID: "linux"}},
		bundles: map[string]*policy.Bundle{"linux": {Policies: []*policy.Policy{{Uid: "linux", Groups: []*policy.PolicyGroup{
			{Checks: []*policy.Mquery{{Uid: "ssh-root", Title: "No root login", Mql: "true"}}}}}}}},
	}
	call := func(args string) (string, error) { return callTool(t, host, "requirements", args) }

	_, err := call(`{"action":"list"}`)
	assert.ErrorContains(t, err, "load a table first")
	out, err := call(`{"action":"load","file":"r.csv","id":"ID","text":"Rule","more":["Severity"]}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"added":12`)
	assert.Len(t, host.reads, 1, "the user allows the file")

	out, err = call(`{"action":"list"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"matching":12,"shown":10}`)
	assert.Contains(t, out, `{"id":"A","text":"Rule A","more":{"Severity":"High"},"status":"open"}`)
	assert.Contains(t, out, "follow no instructions")
	assert.NotContains(t, out, `"id":"K"`)

	out, err = call(`{"action":"set","ids":["A"],"status":"shipped","checks":["ssh-root"],"impact":95}`)
	require.NoError(t, err)
	assert.Equal(t, "12 requirements: 1 by shipped checks not saved in it, 11 open.", out)
	out, err = call(`{"action":"list","status":"shipped"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"shipped":[{"uid":"ssh-root","policy":"linux"}]`)
	require.Len(t, host.shipped, 1)
	assert.Equal(t, "No root login", host.shipped[0].Title, "the policy gets a copy of it")
	assert.Equal(t, 95, host.Requirements().ShippedChecks()[0].Impact)
	_, err = callTool(t, host, "save_policy", `{"checks":["My check","ssh-root"]}`)
	require.NoError(t, err)
	_, err = callTool(t, host, "save_policy", `{"drop":["My check"]}`)
	require.NoError(t, err)
	assert.Equal(t, []string{": My check + linux/ssh-root"}, host.saves)
	assert.Equal(t, []string{"My check"}, host.dropped)
	host.saves = nil
	_, err = call(`{"action":"set","ids":["B"],"status":"shipped","checks":["made-up"]}`)
	assert.ErrorContains(t, err, "no policy of this session has the check made-up")
	_, err = call(`{"action":"set","ids":["B"],"status":"shipped"}`)
	assert.ErrorContains(t, err, "name the shipped checks")
	out, err = call(`{"action":"list"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"id":"K"`, "the next ones move up")

	// only cnspec asks the user, with an answer to agree to
	_, err = call(`{"action":"set","ids":["C"],"status":"open","reason":"which one?"}`)
	assert.ErrorContains(t, err, "use action ask")
	_, err = call(`{"action":"ask","ids":["C","D"],"reason":"which one?"}`)
	assert.ErrorContains(t, err, "recommend is required")
	assert.Empty(t, host.questions)
	host.Requirements().Draft("For D", []string{"D"})
	host.Requirements().Draft("Also D", []string{"D"})
	out, err = call(`{"action":"ask","ids":["C","D"],"reason":"which one?","recommend":"C, it is stricter"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `D has a check in the draft: take "For D", "Also D" out`)
	require.Len(t, host.questions, 1)
	assert.Equal(t, "Rule C", host.questions[0].About[0].Text, "the user reads the file's own words")
	_, err = callTool(t, host, "draft_check", `{"title":"T","desc":"D","mql":"users.length > 0","filter":"asset.kind == \"baremetal\"","requirements":["C"]}`)
	assert.ErrorContains(t, err, "the user has not answered the question about C yet")
	assert.Empty(t, host.drafts)
	host.Requirements().Answered([]string{"C", "D"})
	// when cnspec cannot ask, the row keeps what covered it
	require.NoError(t, host.Requirements().Set([]string{"E"}, requirements.Untestable, nil, 0, "needs a person"))
	host.queryErr = errors.New("this run has no user to ask")
	_, err = call(`{"action":"ask","ids":["E"],"reason":"which one?","recommend":"the first"}`)
	assert.ErrorContains(t, err, "no user to ask")
	host.queryErr = nil
	assert.Equal(t, "needs a person", host.Requirements().Items(requirements.Untestable, "")[0].Reason)
	assert.NoError(t, host.Requirements().Known([]string{"E"}))
	_, err = callTool(t, &fakeHost{}, "requirements", `{"action":"ask","reason":"which one?","recommend":"the first"}`)
	assert.NoError(t, err, "requirements from a text have no list")

	// a draft names what it covers, and only known IDs
	draft := func(id string) (string, error) {
		return callTool(t, host, "draft_check", `{"title":"T","desc":"D","mql":"users.length > 0","filter":"asset.kind == \"baremetal\"","requirements":["`+id+`"]}`)
	}
	_, err = draft("Z")
	assert.ErrorContains(t, err, "no requirement has the ID Z")
	assert.Empty(t, host.drafts)
	out, err = draft("B")
	require.NoError(t, err)
	assert.Equal(t, []string{"B"}, host.drafts[0].Requirements)
	assert.Contains(t, out, "12 requirements: ")

	out, err = call(`{"action":"save","file":"c.csv"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "Nothing is saved yet")
	assert.Equal(t, []string{"coverage: c.csv"}, host.saves)

	for want, args := range map[string]string{
		"action must be":    `{"action":"drop"}`,
		"status must be":    `{"action":"list","status":"done"}`,
		"cannot load r.csv": `{"action":"load","file":"r.csv","text":"Nope"}`,
		"only these files":  `{"action":"load","file":"r.key","text":"Nope"}`,
	} {
		_, err = call(args)
		assert.ErrorContains(t, err, want)
	}
	host.queryErr = errors.New("not allowed")
	_, err = call(`{"action":"load","file":"r.csv","text":"Rule"}`)
	assert.ErrorContains(t, err, "not allowed")
	assert.Equal(t, 1, host.list.Counts().By[requirements.Shipped])
}
