// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/mqlr/lrcore"
)

func catalogHost(t *testing.T) *fakeHost {
	t.Helper()
	lr, err := lrcore.Resolve("../mqlshell/testdata/shell.lr", os.ReadFile)
	require.NoError(t, err)
	schema, err := lrcore.Schema(lr)
	require.NoError(t, err)
	return &fakeHost{schema: schema}
}

// callTool calls one of the tools by name.
func callTool(t *testing.T, host Host, name, args string) (string, error) {
	t.Helper()
	for _, tl := range Tools(forms.Catalog(forms.Embedded()), host) {
		if tl.Name == name {
			return tl.Call(context.Background(), json.RawMessage(args))
		}
	}
	t.Fatalf("no tool %s", name)
	return "", nil
}

func TestSearchKinds(t *testing.T) {
	host := catalogHost(t)
	out, err := callTool(t, host, "search", `{"query":"kubernetes"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"k8s"`, "a target by default")

	_, err = callTool(t, host, "search", `{"searchType":"policy"}`)
	assert.ErrorContains(t, err, "could not reach the policy registry", "no policies anywhere: the reason")
	_, err = callTool(t, host, "search", `{"searchType":"framework"}`)
	assert.ErrorContains(t, err, "/login", "frameworks need a sign-in when no scan had them")

	host.policies = []PolicyRef{{UID: "mondoo-linux-security", Source: "default for ubuntu 24.04"}, {UID: "mondoo-edr-policy", Source: "default for ubuntu 24.04"}}
	host.scans = []Scan{{ID: 1, Report: mustReport(t)}}
	out, err = callTool(t, host, "search", `{"searchType":"policy"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"source":"ran in scan 1"`, "the session's policies first")
	assert.Contains(t, out, `"uid":"mondoo-edr-policy"`)
	out, err = callTool(t, host, "search", `{"searchType":"policy","query":"edr"}`)
	require.NoError(t, err)
	assert.NotContains(t, out, "mondoo-linux-security")

	out, err = callTool(t, host, "search", `{"searchType":"provider","query":"ssh"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"name":"os"`)
	assert.NotContains(t, out, `"k8s"`)

	_, err = callTool(t, host, "search", `{"searchType":"nope"}`)
	assert.ErrorContains(t, err, "searchType must be")
}

func TestScanModes(t *testing.T) {
	host := catalogHost(t)
	for _, mode := range []string{"vuln", "sbom", "aibom", "discover"} {
		out, err := callTool(t, host, "scan", `{"connector":"ssh","mode":"`+mode+`","values":{"user@host":"admin@box"}}`)
		require.NoError(t, err)
		assert.Contains(t, out, "("+mode+")")
	}
	require.Len(t, host.proposals, 4)
	assert.Equal(t, "sbom", host.proposals[1].Mode)
	_, err := callTool(t, host, "scan", `{"connector":"ssh","mode":"rm"}`)
	assert.ErrorContains(t, err, "mode must be one of")
	_, err = callTool(t, host, "scan", `{"connector":"ssh","mode":"sbom","policies":["x"]}`)
	assert.ErrorContains(t, err, "policies only go with mode scan")
	_, err = callTool(t, host, "scan", `{"connector":"ssh","policies":["mondoo-linux-security"]}`)
	require.NoError(t, err)
	assert.Equal(t, []string{"mondoo-linux-security"}, host.proposals[4].Policies)
	assert.Equal(t, "scan", host.proposals[4].Mode)
}

func TestPolicyDetails(t *testing.T) {
	host := catalogHost(t)
	host.scans = []Scan{{ID: 1, Report: mustReport(t)}}
	out, err := callTool(t, host, "policy_details", `{"policy":"linux security"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"title":"Mondoo Linux Security"`)
	assert.Contains(t, out, `"scores":[{"asset":"ubuntu:24.04"`)

	host.policies = []PolicyRef{{UID: "mondoo-edr-policy", Source: "default for ubuntu 24.04"}}
	host.bundles = map[string]*policy.Bundle{"mondoo-edr-policy": {Policies: []*policy.Policy{{
		Uid: "mondoo-edr-policy", Name: "Mondoo EDR Policy", Version: "1.2.0",
		Groups: []*policy.PolicyGroup{{Title: "EDR", Checks: []*policy.Mquery{{Uid: "a"}, {Uid: "b"}}}},
	}}}}
	out, err = callTool(t, host, "policy_details", `{"policy":"mondoo-edr-policy"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"checks":2`)
	assert.Contains(t, out, `"version":"1.2.0"`)
	_, err = callTool(t, host, "policy_details", `{"policy":"nope"}`)
	assert.ErrorContains(t, err, "no policy")
}

func TestRunOutput(t *testing.T) {
	host := catalogHost(t)
	host.report = mustReport(t)
	host.scans = []Scan{{ID: 1, Report: host.report}, {ID: 2, Mode: "sbom", Target: "local", Output: "NAME VERSION\nopenssl 3.0.13\n"}}
	out, err := callTool(t, host, "findings", `{"action":"history"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"mode":"sbom"`)
	out, err = callTool(t, host, "findings", `{"action":"output"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "openssl 3.0.13")
	_, err = callTool(t, host, "findings", `{"action":"summary","scan":2}`)
	assert.ErrorContains(t, err, "read it with action output")
	_, err = callTool(t, host, "findings", `{"action":"output","scan":1}`)
	assert.ErrorContains(t, err, "is a scan")
	out, err = callTool(t, host, "query_details", `{"check":"permissions on /etc/group-"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "/etc/group-")
}

func TestMQLTools(t *testing.T) {
	host := catalogHost(t)
	out, err := callTool(t, host, "mql-compiler", `{"mql":"users { name }"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"compiles":true`)
	out, err = callTool(t, host, "mql-compiler", `{"mql":"userz { name }"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"compiles":false`)
	assert.Contains(t, out, `users`, "a suggestion")

	out, err = callTool(t, host, "mql-schema-providers", `{}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"provider":"test/shell"`)
	out, err = callTool(t, host, "mql-schema-overview", `{"provider":"shell","filter":"pack"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"name":"packages"`)
	assert.NotContains(t, out, `"name":"users"`)
	out, err = callTool(t, host, "mql-schema-resource", `{"resource":"user"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `{"name":"shell","type":"string"}`)
	assert.Contains(t, out, `"defaults":"name"`)
	_, err = callTool(t, host, "mql-schema-resource", `{"resource":"nope"}`)
	assert.ErrorContains(t, err, "mql-schema-suggestion")
	out, err = callTool(t, host, "mql-schema-suggestion", `{"query":"shell"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"name":"user.shell"`)

	out, err = callTool(t, host, "version", `{}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"cnspec":"13.0.0"`)
	assert.Contains(t, out, `"signed_in":false`)
}
