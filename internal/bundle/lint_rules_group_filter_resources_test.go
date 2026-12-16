// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNonHostResourcesIn(t *testing.T) {
	conf := newConf(schema)

	cases := []struct {
		name string
		mql  string
		want []string
	}{
		{"asset field", `asset.platform == "ubuntu"`, nil},
		{"asset list field", `asset.family.contains("unix")`, nil},
		{"field that the os provider adds to asset", `asset.cpes.length > 0`, nil},
		{"core resource", `mondoo.version != ""`, nil},
		{"core resources with an argument", `parse.date("2025-01-01") < time.now`, nil},
		{"resource of the os provider", `packages.length > 0`, nil},
		{"resource of the os provider with an argument", `file("/etc/passwd").exists`, nil},
		{"resource of the network provider", `dns.fqdn != empty`, nil},
		{"resource of another provider", `muser.name != ""`, []string{"muser (mockprovider provider)"}},
		{"another provider on one side of an or", `asset.platform == "ubuntu" || muser.name != ""`, []string{"muser (mockprovider provider)"}},
		{"another provider after an os resource", `file("/etc/passwd").exists && muser.name != ""`, []string{"muser (mockprovider provider)"}},
		{"another provider in a second statement", "asset.family.contains(\"unix\")\nmuser.name != \"\"", []string{"muser (mockprovider provider)"}},
		{"another provider in a block", `["root"].any(muser.name == _)`, []string{"muser (mockprovider provider)"}},
		{"does not compile at all", `asset.platform ==`, nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, nonHostResourcesIn(tc.mql, conf))
		})
	}
}

func TestLintGroupFilterResources_NamesTheOwnerAndTheLine(t *testing.T) {
	b := &Bundle{
		Policies: []*Policy{{
			Uid: "example-policy",
			Groups: []*PolicyGroup{{
				Title: "Users",
				Filters: &Filters{
					Items:       map[string]*Mquery{"0": {Mql: `asset.family.contains("linux") && muser.name != ""`}},
					FileContext: FileContext{Line: 7, Column: 9},
				},
			}},
		}},
	}

	entries := lintGroupFilterResources(newConf(schema), "test.mql.yaml", b)
	require.Len(t, entries, 1)
	assert.Equal(t, GroupFilterNonCoreResourceRuleID, entries[0].RuleID)
	assert.Equal(t, LevelError, entries[0].Level)
	assert.Equal(t, "policy 'example-policy' group 'Users' has a group filter that reads muser (mockprovider provider). "+
		"A group filter runs on every asset, so it must use only asset and the resources of the core, os and network providers. "+
		"Keep the asset conditions in the group filter, and move the other conditions to the filters of the checks and queries. "+
		`Filter: asset.family.contains("linux") && muser.name != ""`, entries[0].Message)
	assert.Equal(t, []Location{{File: "test.mql.yaml", Line: 7, Column: 9}}, entries[0].Location)
}

// A group filter that reads only os and network resources is not reported.
func TestLintGroupFilterResources_HostProvidersAreAllowed(t *testing.T) {
	b := &Bundle{
		Policies: []*Policy{{
			Uid: "example-policy",
			Groups: []*PolicyGroup{{
				Title:   "Linux",
				Filters: &Filters{Items: map[string]*Mquery{"0": {Mql: `file("/etc/os-release").exists && dns.fqdn != empty`}}},
			}},
		}},
	}

	assert.Empty(t, lintGroupFilterResources(newConf(schema), "test.mql.yaml", b))
}

// The filters of a query pack and of its groups are group filters too. The
// filters of checks and queries are not.
func TestLintGroupFilterResources_OnlyGroupFilters(t *testing.T) {
	readsMock := &Filters{Items: map[string]*Mquery{"0": {Mql: `muser.name != ""`}}}
	b := &Bundle{
		Policies: []*Policy{{
			Uid: "example-policy",
			Groups: []*PolicyGroup{{
				Uid:     "example-group",
				Filters: &Filters{Items: map[string]*Mquery{"0": {Mql: `asset.family.contains("unix")`}}},
				Checks:  []*Mquery{{Uid: "example-check", Filters: readsMock}},
			}},
		}},
		Packs: []*QueryPack{{
			Uid:     "example-pack",
			Filters: readsMock,
			Queries: []*Mquery{{Uid: "example-query", Filters: readsMock}},
			Groups: []*QueryGroup{{
				Uid:     "example-pack-group",
				Filters: readsMock,
			}},
		}},
		Queries: []*Mquery{{Uid: "example-global-query", Filters: readsMock}},
	}

	entries := lintGroupFilterResources(newConf(schema), "test.mql.yaml", b)
	require.Len(t, entries, 2)
	assert.Contains(t, entries[0].Message, "query pack 'example-pack' has a group filter")
	assert.Contains(t, entries[1].Message, "query pack 'example-pack' group 'example-pack-group' has a group filter")
}

// A lint:ignore comment drops the finding, as for each other rule.
func TestLintGroupFilterResources_Ignore(t *testing.T) {
	const data = `policies:
  - uid: example-policy
    name: Example
    version: 1.0.0
    groups:
      - title: Example
        # lint:ignore group-filter-non-core-resource the group is split in a later release
        filters: muser.name != ""
        checks:
          - uid: example-check
queries:
  - uid: example-check
    title: Example
    mql: asset.name != ""
`
	parsed, err := ParseYaml([]byte(data))
	require.NoError(t, err)

	entries := lintGroupFilterResources(newConf(schema), "test.mql.yaml", parsed)
	require.Len(t, entries, 1)
	assert.Empty(t, applyLintIgnores("test.mql.yaml", []byte(data), entries))
}
