// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package mqlshell

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers-sdk/v1/mqlr/lrcore"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
)

func testSchema(t *testing.T) *resources.Schema {
	t.Helper()
	lr, err := lrcore.Resolve("testdata/shell.lr", os.ReadFile)
	require.NoError(t, err)
	schema, err := lrcore.Schema(lr)
	require.NoError(t, err)
	return schema
}

func compile(t *testing.T, schema *resources.Schema, src string) *llx.CodeBundle {
	t.Helper()
	b, err := mqlc.Compile(src, nil, mqlc.NewConfig(schema, mql.DefaultFeatures))
	require.NoError(t, err, src)
	return b
}

func TestUsed(t *testing.T) {
	s := testSchema(t)
	for src, want := range map[string][]string{
		`users { name shell }`:              {"user", "users"},
		`command("id").stdout`:              {"command"},
		`os.base.command("id").stdout`:      {"command"},
		`os.windows.powershell("x").stdout`: {"powershell"},
		`machine.checks { exitcode }`:       {"command", "machine"},
		`machine.checks.length`:             {"command", "machine"},
		`machine.probe`:                     {"command", "machine"},
		`machine.owners`:                    {"machine", "user"},
		`users.where(shell == "/bin/bash")`: {"user", "users"},
		`"a string" + "another"`:            nil,
	} {
		assert.Equal(t, want, Used(compile(t, s, src), s), src)
	}
}

func TestCheck(t *testing.T) {
	s := testSchema(t)
	agent := Rule{Permissions: ResourcePermissions{Deny: []string{"command", "powershell"}}, Source: "(the default for agent queries)"}

	// a deny of the script resources holds under any name
	for _, src := range []string{
		`command("id").stdout`, `os.base.command("id").stdout`,
		`powershell("Get-Process").stdout`, `os.windows.powershell("x").stdout`, `os.any.powershell("x").stdout`,
	} {
		err := Check(compile(t, s, src), s, agent)
		var d *DisabledError
		require.True(t, errors.As(err, &d), src)
		assert.Contains(t, []string{"command", "powershell"}, d.Resource, src)
	}
	err := Check(compile(t, s, `command("id").stdout`), s, agent)
	assert.EqualError(t, err, `resource "command" is disabled by permissions.deny (the default for agent queries)`)
	err = Check(compile(t, s, `os.base.command("id").stdout`), s, agent)
	assert.EqualError(t, err, `resource "os.base.command" (command) is disabled by permissions.deny (the default for agent queries)`)

	// reached through a field: a resource, or a list or map of them
	for _, src := range []string{`machine.checks { exitcode }`, `machine.checks.length`, `machine.probe`} {
		assert.Error(t, Check(compile(t, s, src), s, agent), src)
	}
	assert.NoError(t, Check(compile(t, s, `users { name shell }`), s, agent))

	// a denied type is denied wherever it shows up
	user := Rule{Permissions: ResourcePermissions{Deny: []string{"user"}}, Source: "in /etc/opt/mondoo/mondoo.yml"}
	assert.EqualError(t, Check(compile(t, s, `machine.owners`), s, user),
		`resource "user" is disabled by permissions.deny in /etc/opt/mondoo/mondoo.yml`)
	assert.Error(t, Check(compile(t, s, `users.length`), s, user))
	// an entry that names an alias denies what it points to
	alias := Rule{Permissions: ResourcePermissions{Deny: []string{"os.base.user"}}}
	assert.Error(t, Check(compile(t, s, `users { name }`), s, alias))

	// deny wins: the user's deny applies whatever else is set
	assert.Error(t, Check(compile(t, s, `users { name }`), s, Rule{}, user))

	// a non-empty allow fails closed: nothing runs
	allow := Rule{Permissions: ResourcePermissions{Allow: []string{"users", "user"}}}
	assert.ErrorIs(t, Check(compile(t, s, `users { name }`), s, allow), ErrAllowUnsupported)
	assert.ErrorIs(t, Check(compile(t, s, `"x"`), s, allow), ErrAllowUnsupported)

	// the user's own queries are not under the agent default
	assert.NoError(t, Check(compile(t, s, `command("id").stdout`), s))
	assert.NoError(t, Check(compile(t, s, `command("id").stdout`), s, Rule{}))
}

func TestUnknown(t *testing.T) {
	s := testSchema(t)
	assert.Equal(t, []string{`permissions.deny: no resource named "kommand"`},
		Unknown(s, Rule{Permissions: ResourcePermissions{Deny: []string{"command", "kommand", "os.base.command"}}}))
}

// Used lists the resources a compiled query creates or reads: every
// resource it creates by name, every resource whose field it reads, and
// every resource type a value of it has, including the elements of lists
// and maps. It is the check mql's runtime will make at its two doors
// (resource creation and field reads), done on the bundle before it runs.
func Used(bundle *llx.CodeBundle, schema resources.ResourcesSchema) []string {
	var ids []string
	for _, u := range usedIn(bundle, schema) {
		if !slices.Contains(ids, u.id) {
			ids = append(ids, u.id)
		}
	}
	slices.Sort(ids)
	return ids
}

func TestUserRuleFromTheEnvironment(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("permissions", map[string]any{"deny": []string{"socket"}})
	assert.Equal(t, []string{"socket"}, UserRule().Permissions.Deny)

	t.Setenv("MONDOO_PERMISSIONS_DENY", "http.get, file")
	rule := UserRule()
	assert.Equal(t, []string{"http.get", "file"}, rule.Permissions.Deny)
	assert.Equal(t, "in MONDOO_PERMISSIONS_DENY", rule.Source)
}

func TestNeeds(t *testing.T) {
	s := testSchema(t)
	sess := NewTestSession("host", s, func(src string) (*llx.CodeBundle, error) {
		return mqlc.Compile(src, nil, mqlc.NewConfig(s, mql.DefaultFeatures))
	}, nil)
	get := []string{"http.get"}
	for src, want := range map[string]struct{ auto, approve Needed }{
		`users { name }`:                                             {},
		`http.get("https://a.example").body`:                         {approve: Needed{Network: get}},
		`os.base.http.get("https://a.example").body`:                 {approve: Needed{Network: get}},
		`site.pages.length`:                                          {approve: Needed{Network: get}},
		`users { http.get("https://a.example/" + name).body }`:       {approve: Needed{Network: get}},
		`dns("a.example").records`:                                   {approve: Needed{Network: []string{"dns"}}},
		`command("id").stdout`:                                       {Needed{Commands: []string{"command"}}, Needed{Commands: []string{"command"}}},
		`os.windows.powershell("x").stdout`:                          {Needed{Commands: []string{"powershell"}}, Needed{Commands: []string{"powershell"}}},
		`command("id").stdout == http.get("https://a.example").body`: {Needed{Commands: []string{"command"}}, Needed{Commands: []string{"command"}, Network: get}},
	} {
		for mode, want := range map[Mode]Needed{ModeAuto: want.auto, ModeApprove: want.approve} {
			got, err := sess.Needs(src, mode)
			require.NoError(t, err, src)
			assert.Equal(t, want, got, "%s in %s mode", src, mode)
			assert.Equal(t, len(want.Uses()) == 0, got.None(), src)
		}
	}
	_, err := sess.Needs("nosuch", ModeAuto)
	assert.Error(t, err, "a query that does not compile is never known to need nothing")
}

func TestParseMode(t *testing.T) {
	for in, want := range map[string]Mode{"": ModeAuto, "auto": ModeAuto, "approve": ModeApprove, " Approve ": ModeApprove} {
		got, err := ParseMode(in)
		require.NoError(t, err)
		assert.Equal(t, want, got, in)
	}
	_, err := ParseMode("yolo")
	assert.EqualError(t, err, `the mode is auto or approve, not "yolo"`)
}
