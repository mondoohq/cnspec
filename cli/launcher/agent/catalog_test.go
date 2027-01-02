// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// tlsBundle is a policy with two checks: one the group holds itself, one it
// names by UID with the text in the bundle's queries.
func tlsBundle() *policy.Bundle {
	return &policy.Bundle{
		Policies: []*policy.Policy{{
			Uid: "mondoo-tls-security", Name: "Mondoo TLS/SSL Security",
			Groups: []*policy.PolicyGroup{{Title: "Valid TLS/SSL certificate", Checks: []*policy.Mquery{
				{Uid: "tls-no-p256-ca"},
				{Uid: "tls-cert-not-expired", Title: "Certificate is not expired", Mql: "tls.certificates.first.expiresIn.days > 0"},
			}}},
		}},
		Queries: []*policy.Mquery{{
			Uid: "tls-no-p256-ca", Title: "Ensure no certificate authority in the chain uses an ECDSA P-256 key",
			Mql:    "tls.certificates.where(isCA).none(publicKeyCurve == \"P-256\")\n",
			Impact: &policy.Impact{Value: &policy.ImpactValue{Value: 80}},
			Docs:   &policy.MqueryDocs{Desc: "This check fails when an intermediate has a P-256 key.\n\n**Why this matters**\n\nChrome stops trusting them."},
		}},
	}
}

func TestChecks(t *testing.T) {
	host := catalogHost(t)
	_, err := callTool(t, host, "search", `{"searchType":"check"}`)
	assert.ErrorContains(t, err, "query is required")
	_, err = callTool(t, host, "search", `{"searchType":"check","query":"p-256"}`)
	assert.ErrorContains(t, err, "could not reach the policy registry", "no policies anywhere: the reason")

	host.policies = []PolicyRef{{UID: "mondoo-tls-security", Source: "default for host"}, {UID: "mondoo-http-security", Source: "default for host"}}
	host.bundles = map[string]*policy.Bundle{"mondoo-tls-security": tlsBundle()}

	out, err := callTool(t, host, "search", `{"searchType":"check","query":"certificate authority P-256"}`)
	require.NoError(t, err)
	var res struct {
		Checks []CheckRef
		Unread []string
		More   int
	}
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	require.Len(t, res.Checks, 1)
	c := res.Checks[0]
	assert.Equal(t, "tls-no-p256-ca", c.UID)
	assert.Equal(t, int32(80), c.Impact)
	assert.Equal(t, "mondoo-tls-security", c.Policy)
	assert.Equal(t, `tls.certificates.where(isCA).none(publicKeyCurve == "P-256")`, c.MQL, "the MQL the agent runs with query")
	assert.Equal(t, "This check fails when an intermediate has a P-256 key.", c.About, "the first paragraph only")
	assert.Equal(t, []string{"mondoo-http-security"}, res.Unread, "a bundle that cannot be read is named, not fatal")

	out, err = callTool(t, host, "search", `{"searchType":"check","query":"expired"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"uid":"tls-cert-not-expired"`, "a check the group holds itself")

	_, err = callTool(t, host, "search", `{"searchType":"check","query":"sudoers"}`)
	assert.ErrorContains(t, err, "no policy check covers this", "the agent is told what to say")

	out, err = callTool(t, host, "search", `{"searchType":"check","category":"mondoo-tls-security"}`)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	assert.Len(t, res.Checks, 2, "a policy's checks without words")
	_, err = callTool(t, host, "search", `{"searchType":"check","category":"nope"}`)
	assert.ErrorContains(t, err, "no policy")

	// More checks than the tool returns: it says how many it left out.
	big := &policy.Bundle{Policies: []*policy.Policy{{Uid: "big", Groups: []*policy.PolicyGroup{{}}}}}
	for i := 0; i < maxChecks+3; i++ {
		big.Policies[0].Groups[0].Checks = append(big.Policies[0].Groups[0].Checks,
			&policy.Mquery{Uid: fmt.Sprintf("tls-%d", i), Title: "TLS check", Mql: "true"})
	}
	host.policies = []PolicyRef{{UID: "big", Source: "default for host"}}
	host.bundles = map[string]*policy.Bundle{"big": big}
	out, err = callTool(t, host, "search", `{"searchType":"check","query":"tls"}`)
	require.NoError(t, err)
	res.More, res.Checks = 0, nil
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	assert.Len(t, res.Checks, maxChecks)
	assert.Equal(t, 3, res.More)

	// A scan of the session: its bundle is searched too, and first.
	host.scans = []Scan{{ID: 1, Report: &policy.ReportCollection{Bundle: tlsBundle()}}}
	out, err = callTool(t, host, "search", `{"searchType":"check","query":"p-256"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"source":"ran in scan 1"`)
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

// platformCheck is a check as a search of Mondoo Platform finds it.
func platformCheck(uid, title, mql, source string) FoundCheck {
	mrn := "//policy.api.mondoo.app/queries/" + uid
	return FoundCheck{Source: source, Bundle: &policy.Bundle{
		Queries: []*policy.Mquery{{Mrn: mrn, Title: title, Mql: mql}},
		Policies: []*policy.Policy{{Mrn: "//policy.api.mondoo.app/policies/big", Name: "Big", Groups: []*policy.PolicyGroup{
			{Checks: []*policy.Mquery{{Mrn: mrn}}}}}},
	}}
}

func TestSearchChecksInPlatform(t *testing.T) {
	host := &fakeHost{
		policies: []PolicyRef{{UID: "linux", Source: "default"}},
		bundles: map[string]*policy.Bundle{"linux": {Policies: []*policy.Policy{{Uid: "linux", Groups: []*policy.PolicyGroup{
			{Checks: []*policy.Mquery{{Uid: "ssh-root", Title: "No SSH root login", Mql: "local"}}}}}}}},
	}
	search := func(args string) (string, error) { return callTool(t, host, "search", args) }

	// not signed in: the policies here
	out, err := search(`{"searchType":"check","query":"ssh root"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"uid":"ssh-root"`)
	assert.NotContains(t, out, "latform")
	_, err = search(`{"searchType":"check","query":"kerberos"}`)
	assert.ErrorContains(t, err, `no check matches "kerberos" in linux. Try`)

	// signed in: also what the platform finds
	host.platform = PlatformChecks{Asked: true, Others: 3, Unread: []string{"Broken"}, Checks: []FoundCheck{
		platformCheck("ssh-root", "No SSH root login", "theirs", "from Mondoo Platform"),
		platformCheck("krb", "Kerberos tickets expire", "krb.ok == true", "from Mondoo Platform, not enabled in the space"),
	}}
	out, err = search(`{"searchType":"check","query":"kerberos"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"uid":"krb"`)
	assert.Contains(t, out, `"policy":"big"`)
	assert.Contains(t, out, `"mql":"krb.ok == true"`)
	assert.Contains(t, out, "not enabled in the space")
	assert.Contains(t, out, `"for_other_systems":3`)
	assert.Contains(t, out, `"unread":["Broken"]`)
	out, err = search(`{"searchType":"check","query":"ssh root"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"mql":"local"`, "a check cnspec has here comes from here")
	assert.NotContains(t, out, "theirs")
	n := len(host.searched)
	_, err = search(`{"searchType":"check","category":"linux"}`)
	require.NoError(t, err)
	assert.Len(t, host.searched, n, "the checks of one policy need no search")

	// a found check covers a requirement, with its text
	copies, err := shippedChecks(context.Background(), host, []string{"krb"})
	require.NoError(t, err)
	src, err := copies[0].Sources()
	require.NoError(t, err)
	assert.Equal(t, "krb.ok == true", src[0].MQL)
	_, err = callTool(t, host, "save_policy", `{"checks":["krb"]}`)
	require.NoError(t, err)
	assert.Equal(t, []string{":  + big/krb"}, host.saves)

	// the platform alone is enough
	host.policies = nil
	_, err = search(`{"searchType":"check","query":"kerberos"}`)
	require.NoError(t, err)

	// it fails: the policies here, and why
	host.policies = []PolicyRef{{UID: "linux", Source: "default"}}
	host.platform, host.searchErr = PlatformChecks{Asked: true}, errors.New("no permission")
	out, err = search(`{"searchType":"check","query":"ssh root"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"uid":"ssh-root"`)
	assert.Contains(t, out, `"platform":"no permission, so cnspec searched only the policies it has here"`)
	_, err = search(`{"searchType":"check","query":"kerberos"}`)
	assert.ErrorContains(t, err, "no permission")
}
