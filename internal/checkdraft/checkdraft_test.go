// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package checkdraft

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/bundle"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

// osSchema has the resources of the os and the network provider; neither needs
// to be installed.
func osSchema() resources.ResourcesSchema { return testutils.LinuxMock().Schema() }

// Lint knows the values of asset.platform and asset.family from the installed
// providers, and the tests run without any.
const baremetal = `asset.kind == "baremetal"`

func TestVerdict(t *testing.T) {
	schema := osSchema()
	for src, ok := range map[string]bool{
		`users.all(uid >= 0)`:                                                      true,
		`sshd.config.params["PermitRootLogin"] == "no"`:                            true,
		`sshd.config { params["PermitRootLogin"] == "no" }`:                        true,
		`packages { name != empty }`:                                               true,
		"users.all(uid >= 0)\nusers.none(name == \"guest\")":                       true,
		`if (package("openssh-server").installed) { sshd.config.params != empty }`: true,
		`(users.length > 0 || packages.length > 0) && users.length < 100`:          true,

		`packages`:                       false,
		`packages { name }`:              false,
		`os.hostname`:                    false,
		`sshd.config`:                    false,
		`users.where(uid == 0)`:          false,
		`users.where(uid == 0) { name }`: false,
		"users.all(uid >= 0)\nusers.where(uid == 0)": false,
	} {
		code, err := compile(schema, src)
		require.NoError(t, err, src)
		if ok {
			assert.NoError(t, Verdict(code), src)
		} else {
			assert.ErrorContains(t, Verdict(code), "no verdict", src)
		}
	}
}

// unusual are shipped checks with a statement that gives no verdict of its own.
// A draft states it as an assertion, or leaves it out.
var unusual = map[string]bool{
	"mondoo-tls-security-cert-no-cert-expired": true, // shows the certificate's name before its switch
	"windows-update-readiness-service-enabled": true, // a block of two bool fields, without == true
}

// Every check in content/ that compiles with the installed providers has a
// verdict: what the project ships must be something a user can draft.
func TestVerdictOfShippedChecks(t *testing.T) {
	schema := osSchema()
	if os.Getenv("CNSPEC_ALL_CONTENT") != "" { // with every installed provider
		schema = providers.DefaultRuntime().Schema()
	}
	files, err := filepath.Glob("../../content/*.mql.yaml")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	judged := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		require.NoError(t, err)
		b, err := bundle.ParseYaml(data)
		require.NoError(t, err)
		checks := b.Queries
		for _, p := range b.Policies {
			for _, g := range p.Groups {
				checks = append(checks, g.Checks...)
			}
		}
		for _, q := range checks {
			if q.Mql == "" || len(q.Props) > 0 {
				continue
			}
			code, err := compile(schema, q.Mql)
			if err != nil {
				continue // a provider that is not installed
			}
			judged++
			if err := Verdict(code); err != nil && !unusual[q.Uid] {
				t.Errorf("%s: %s: %v\n%s", filepath.Base(f), q.Uid, err, q.Mql)
			}
		}
	}
	t.Logf("%d checks", judged)
	assert.Greater(t, judged, 500)
}

func TestPrepare(t *testing.T) {
	schema := osSchema()
	good := Draft{Title: " Root is the only\nuser with uid 0", Desc: "Others would be root too.",
		MQL: "users.where( uid==0 ).all(name  ==  \"root\")\x1b[2K", Filter: baremetal, Impact: 90}
	_, err := Prepare(schema, good)
	require.ErrorContains(t, err, "does not compile", "what is left of the escape sequence is seen")
	good.MQL = strings.TrimSuffix(good.MQL, "\x1b[2K")
	d, err := Prepare(schema, good)
	require.NoError(t, err)
	assert.Equal(t, "Root is the only user with uid 0", d.Title)
	assert.Equal(t, "os", d.Provider)
	assert.Equal(t, `users.where(uid == 0).all(name == "root")`, d.MQL, "formatted")

	// what is reviewed is what the file gets
	file := filepath.Join(t.TempDir(), "x.mql.yaml")
	plan, err := bundle.PlanChecks(file, []bundle.NewCheck{d.NewCheck()}, nil)
	require.NoError(t, err)
	b, err := bundle.ParseYaml(plan.Data)
	require.NoError(t, err)
	q := b.Policies[0].Groups[0].Checks[0]
	assert.Equal(t, d.MQL, strings.TrimSpace(q.Mql))
	assert.Equal(t, d.Title, q.Title)
	assert.Equal(t, d.Desc, strings.TrimSpace(q.Docs.Desc))

	for want, change := range map[string]func(*Draft){
		"title is required":        func(d *Draft) { d.Title = " \n" },
		"over 75 characters":       func(d *Draft) { d.Title = strings.Repeat("x", 76) },
		"mql is required":          func(d *Draft) { d.MQL = "" },
		"filter is required":       func(d *Draft) { d.Filter = "" },
		"impact is 1 to 100":       func(d *Draft) { d.Impact = 101 },
		"the mql does not compile": func(d *Draft) { d.MQL = "userz.all(uid == 0)" },
		"no verdict":               func(d *Draft) { d.MQL = "users.where(uid == 0)" },
		"the filter does not":      func(d *Draft) { d.Filter = "nope" },
		"it must be true or false": func(d *Draft) { d.Filter = "asset.platform" },
	} {
		bad := good
		change(&bad)
		_, err := Prepare(schema, bad)
		assert.ErrorContains(t, err, want)
	}
}

func TestPassesEmpty(t *testing.T) {
	schema := osSchema()
	assert.True(t, PassesEmpty(schema, `users.all(uid >= 0)`))
	assert.True(t, PassesEmpty(schema, `users.none(uid == 7)`))
	assert.False(t, PassesEmpty(schema, `users.any(uid == 0)`))
	assert.False(t, PassesEmpty(schema, `users.length > 0`))
}

func TestBareVersion(t *testing.T) {
	schema := osSchema()
	const newer = `version(package("git").version) >= version("2.40")`
	for src, want := range map[string]bool{
		newer: true,
		`package("git").installed` + "\n" + newer:                    true,
		`version("2.40") <= version(package("git").version)`:         true,
		`package("git").installed && ` + newer:                       false,
		newer + ` && package("git").installed`:                       true,
		newer + ` && version(package("git").version) < version("9")`: true,
		`package("git").version == empty || ` + newer:                false,
		`package("git").version >= version("2.40")`:                  false,
		`version("8.0") >= version("2.40")`:                          false,
		`users.length > 0`:                                           false,
	} {
		assert.Equal(t, want, BareVersion(schema, src), src)
	}
}
