// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNonCoreResourcesIn(t *testing.T) {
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
		{"resource of the os provider", `packages.length > 0`, []string{"packages (os provider)"}},
		{"resource of the os provider with an argument", `file("/etc/passwd").exists`, []string{"file (os provider)"}},
		{"os resource on one side of an or", `asset.platform == "ubuntu" || package("bash").installed`, []string{"package (os provider)"}},
		{"os resource in a second statement", "asset.family.contains(\"unix\")\nfile(\"/etc/passwd\").exists", []string{"file (os provider)"}},
		{"os resource in a block", `["/etc/passwd"].any(file(_).exists)`, []string{"file (os provider)"}},
		{"does not compile at all", `asset.platform ==`, nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, nonCoreResourcesIn(tc.mql, conf))
		})
	}
}

func TestNonHostResourcesIn(t *testing.T) {
	conf := newConf(schema)

	cases := []struct {
		name string
		mql  string
		want []string
	}{
		{"asset field", `asset.platform == "ubuntu"`, nil},
		{"resource of the os provider", `file("/etc/passwd").exists`, nil},
		{"resource of the network provider", `dns.fqdn != empty`, nil},
		{"resource of another provider", `muser.name != ""`, []string{"muser (mockprovider provider)"}},
		{"another provider after an os resource", `file("/etc/passwd").exists && muser.name != ""`, []string{"muser (mockprovider provider)"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, nonHostResourcesIn(tc.mql, conf))
		})
	}
}

// A group filter that reads a resource of a provider other than os and
// network is an error, also after an os resource. The finding names the
// resource of the other provider.
func TestLintGroupFilterResources_OtherProviderIsAnError(t *testing.T) {
	b := &Bundle{
		Policies: []*Policy{{
			Uid: "example-policy",
			Groups: []*PolicyGroup{{
				Title:   "Users",
				Filters: &Filters{Items: map[string]*Mquery{"0": {Mql: `file("/etc/passwd").exists && muser.name != ""`}}},
			}},
		}},
	}

	entries := lintGroupFilterResources(newConf(schema), "test.mql.yaml", b)
	require.Len(t, entries, 1)
	assert.Equal(t, LevelError, entries[0].Level)
	assert.Contains(t, entries[0].Message, "policy 'example-policy' group 'Users' has a group filter that reads muser (mockprovider provider). ")
}

func TestLintGroupFilterResources_NamesTheOwnerAndTheLine(t *testing.T) {
	b := &Bundle{
		Policies: []*Policy{{
			Uid: "example-policy",
			Groups: []*PolicyGroup{{
				Title: "Linux",
				Filters: &Filters{
					Items:       map[string]*Mquery{"0": {Mql: `asset.family.contains("linux") && file("/etc/os-release").exists`}},
					FileContext: FileContext{Line: 7, Column: 9},
				},
			}},
		}},
	}

	entries := lintGroupFilterResources(newConf(schema), "test.mql.yaml", b)
	require.Len(t, entries, 1)
	assert.Equal(t, GroupFilterNonCoreResourceRuleID, entries[0].RuleID)
	assert.Equal(t, LevelWarning, entries[0].Level)
	assert.Equal(t, "policy 'example-policy' group 'Linux' has a group filter that reads file (os provider). "+
		"A group filter runs on every asset, so it must use only asset and the other core resources that each client has built in. "+
		"Keep the asset conditions in the group filter, and move the other conditions to the filters of the checks and queries. "+
		`Filter: asset.family.contains("linux") && file("/etc/os-release").exists`, entries[0].Message)
	assert.Equal(t, []Location{{File: "test.mql.yaml", Line: 7, Column: 9}}, entries[0].Location)
}

// The filters of a query pack and of its groups are group filters too. The
// filters of checks and queries are not.
func TestLintGroupFilterResources_OnlyGroupFilters(t *testing.T) {
	readsFile := &Filters{Items: map[string]*Mquery{"0": {Mql: `file("/etc/passwd").exists`}}}
	b := &Bundle{
		Policies: []*Policy{{
			Uid: "example-policy",
			Groups: []*PolicyGroup{{
				Uid:     "example-group",
				Filters: &Filters{Items: map[string]*Mquery{"0": {Mql: `asset.family.contains("unix")`}}},
				Checks:  []*Mquery{{Uid: "example-check", Filters: readsFile}},
			}},
		}},
		Packs: []*QueryPack{{
			Uid:     "example-pack",
			Filters: readsFile,
			Queries: []*Mquery{{Uid: "example-query", Filters: readsFile}},
			Groups: []*QueryGroup{{
				Uid:     "example-pack-group",
				Filters: readsFile,
			}},
		}},
		Queries: []*Mquery{{Uid: "example-global-query", Filters: readsFile}},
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
        filters: file("/etc/passwd").exists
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
