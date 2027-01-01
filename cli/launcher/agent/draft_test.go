// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

func TestDraftCheck(t *testing.T) {
	host := &fakeHost{schema: testutils.LinuxMock().Schema(), draftRun: DraftRun{Target: "box", Result: "fail", Out: "false"}}
	draft := func(change map[string]any) (string, error) {
		args := map[string]any{"title": "Only root has uid 0", "desc": "Others would be root too.", "impact": 90,
			"mql": `users.where(uid==0).all(name == "root")`, "filter": `asset.kind == "baremetal"`}
		for k, v := range change {
			args[k] = v
		}
		return callTool(t, host, "draft_check", jsonText(args))
	}

	out, err := draft(nil)
	require.NoError(t, err)
	assert.Contains(t, out, "It fails on box")
	assert.Contains(t, out, "Nothing is saved")
	require.Len(t, host.drafts, 1)
	assert.Equal(t, `users.where(uid == 0).all(name == "root")`, host.drafts[0].MQL, "the host gets it as it is saved")
	assert.Equal(t, 90, host.drafts[0].Impact)

	for result, want := range map[string]string{
		"": "Not tried", "pass": "empty list", "skip": "would skip it", "error": "its result is: error",
	} {
		host.draftRun.Result = result
		out, err = draft(nil)
		require.NoError(t, err)
		assert.Contains(t, out, want)
	}

	assert.NotContains(t, out, "version()")
	out, err = draft(map[string]any{"mql": `version(package("git").version) >= version("2.40")`})
	require.NoError(t, err)
	assert.Contains(t, out, "version() of a value that is missing")

	out, err = callTool(t, host, "save_policy", `{"file":"policies/team.mql.yaml","checks":["A","B"]}`)
	require.NoError(t, err)
	assert.Contains(t, out, "Nothing is saved yet")
	_, err = callTool(t, host, "save_policy", `{}`)
	require.NoError(t, err)
	assert.Equal(t, []string{"policies/team.mql.yaml: A, B", ": "}, host.saves)

	// what is wrong goes back to the agent, and the user is not asked
	host.drafts = nil
	for want, change := range map[string]map[string]any{
		"no verdict":       {"mql": `users.where(uid == 0)`},
		"does not compile": {"mql": `users.all(uidd == 0)`},
		"filter":           {"filter": ""},
	} {
		_, err = draft(change)
		assert.ErrorContains(t, err, want)
	}
	assert.Empty(t, host.drafts)
	host.queryErr = errors.New("the user denied this query")
	_, err = draft(nil)
	assert.ErrorContains(t, err, "denied")
	_, err = callTool(t, host, "save_policy", `{}`)
	assert.ErrorContains(t, err, "denied")
}

func TestCompilerTellsVerdict(t *testing.T) {
	host := catalogHost(t)
	out, err := callTool(t, host, "mql-compiler", `{"mql":"users"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"check":"no: `)
	out, err = callTool(t, host, "mql-compiler", `{"mql":"users.length > 0"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"check":true`)
}

// A requirement in the user's words finds the shipped check for it, though
// the check does not have all of them.
func TestChecksByRequirement(t *testing.T) {
	data, err := os.ReadFile("../../../content/mondoo-linux-security.mql.yaml")
	require.NoError(t, err)
	b, err := policy.BundleFromYAML(data)
	require.NoError(t, err)
	host := catalogHost(t)
	host.policies = []PolicyRef{{UID: "mondoo-linux-security", Source: "default"}}
	host.bundles = map[string]*policy.Bundle{"mondoo-linux-security": b}
	closest := false
	for q, uid := range map[string]string{
		"administrators must not log in as root over ssh":      "mondoo-linux-security-ssh-root-login-is-disabled",
		"the shadow password file is not readable by everyone": "mondoo-linux-security-permissions-on-etcshadow-are-configured",
		"kernel must randomize the address space layout":       "mondoo-linux-security-address-space-layout-randomization-aslr-is-enabled",
	} {
		out, err := callTool(t, host, "search", jsonText(map[string]string{"searchType": "check", "query": q}))
		require.NoError(t, err)
		var res struct {
			Note   string
			Checks []CheckRef
		}
		require.NoError(t, json.Unmarshal([]byte(out), &res))
		closest = closest || strings.Contains(res.Note, "come closest")
		assert.LessOrEqual(t, len(res.Checks), maxChecks)
		var uids []string
		for _, c := range res.Checks {
			uids = append(uids, c.UID)
		}
		assert.Contains(t, uids, uid, q)
	}
	assert.True(t, closest, "one of them at least has words no check has")
}
