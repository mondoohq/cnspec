// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testFilterPlatformLint() *filterPlatformLint {
	conf := newConf(schema)
	conf.Schema = catalogSchema(schema)
	return &filterPlatformLint{conf: conf, assets: catalogAssets(testCatalog), verdicts: map[string]filterVerdict{}}
}

// A condition is a part of a filter between && and ||. The rule names each
// condition that no catalog asset satisfies.
func TestFilterVerdict_ConditionsThatAreNeverTrue(t *testing.T) {
	cases := []struct {
		name string
		mql  string
		want []string
	}{
		{"family used as platform", `asset.platform == "tailscale"`, []string{`asset.platform == "tailscale"`}},
		{"platform used as family", `asset.family.contains("tailscale-org")`, []string{`asset.family.contains("tailscale-org")`}},
		{"one side of an or", `asset.platform == "tailscale" || asset.platform == "tailscale-org"`, []string{`asset.platform == "tailscale"`}},
		{"two sides of an or", `asset.platform == "okta" || asset.platform == 'tailscale'`, []string{`asset.platform == "okta"`, `asset.platform == "tailscale"`}},
		{"regular expression that matches nothing", `asset.platform == /^okta/`, []string{`asset.platform == /^okta/`}},
		{"kind that no entry has", `asset.platform == "ubuntu" && asset.kind == "network"`, []string{`asset.kind == "network"`}},
		{"in parentheses", `asset.family.contains("linux") && (asset.platform == "ubuntu" || asset.platform == "linux")`, []string{`asset.platform == "linux"`}},
		{"before a resource", `asset.platform == "tailscale" && file("/etc/passwd").exists`, []string{`asset.platform == "tailscale"`}},
		{"after a resource", `file("/etc/passwd").exists && asset.platform == "tailscale"`, []string{`asset.platform == "tailscale"`}},
		{"or a resource", `asset.platform == "tailscale" || file("/etc/passwd").exists`, []string{`asset.platform == "tailscale"`}},
		{"and a field outside the catalog", `asset.platform == "tailscale" && asset.version == "1"`, []string{`asset.platform == "tailscale"`}},
		{"first of two statements", "asset.platform == \"tailscale\"\nfile(\"/etc/passwd\").exists", []string{`asset.platform == "tailscale"`}},
		{"second of two statements", "file(\"/etc/passwd\").exists\nasset.platform == \"tailscale\"", []string{`asset.platform == "tailscale"`}},
		{"string on the left", `"tailscale" == asset.platform`, []string{`"tailscale" == asset.platform`}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, filterVerdict{neverTrue: tc.want}, testFilterPlatformLint().verdict(tc.mql))
		})
	}
}

// Each condition can be true, and still no catalog asset satisfies all of
// them together.
func TestFilterVerdict_SelectsNone(t *testing.T) {
	cases := []struct {
		name string
		mql  string
	}{
		{"name and family of different entries", `asset.platform == "ubuntu" && asset.family.contains("tailscale")`},
		{"kind of another entry", `asset.platform == "ubuntu" && asset.kind == "api"`},
		{"two statements of different entries", "asset.family.contains(\"tailscale\")\nasset.kind == \"baremetal\""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, filterVerdict{selectsNone: true}, testFilterPlatformLint().verdict(tc.mql))
		})
	}
}

func TestFilterVerdict_NoFinding(t *testing.T) {
	cases := []struct {
		name string
		mql  string
	}{
		{"platform of the catalog", `asset.platform == "tailscale-org"`},
		{"family of the catalog", `asset.family.contains("tailscale")`},
		{"name and family of one entry", `asset.platform == "ubuntu" && asset.family.contains("linux")`},
		{"regular expression that matches", `asset.platform == /^tailscale-/`},
		{"kind of the entry", `asset.platform == "ubuntu" && asset.kind == "container"`},
		{"runtime of the entry", `asset.platform == "tailscale-org" && asset.runtime == "tailscale"`},
		{"runtime that the entry does not declare", `asset.platform == "ubuntu" && asset.runtime == "docker-container"`},
		{"two statements of one entry", "asset.family.contains(\"tailscale\")\nasset.kind == \"api\""},
		{"not equal", `asset.platform != "tailscale"`},
		{"known platform and a field outside the catalog", `asset.platform == "ubuntu" && asset.version == "24.04"`},
		{"only a field outside the catalog", `asset.version == "24.04"`},
		{"known platform and a resource", `asset.platform == "ubuntu" && file("/etc/passwd").exists`},
		{"only a resource", `mondoo.version != ""`},
		{"does not compile", `asset.platform ==`},
		// A block on a list gives false, not an error, when the resource in
		// it has no value. The rule must not judge such a condition.
		{"list of paths with a resource in a block", `["/etc/a", "/etc/b"].any(file(_).exists)`},
		{"each condition can be true, with a resource", `asset.platform == "ubuntu" && asset.family.contains("tailscale") && file("/etc/passwd").exists`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, filterVerdict{}, testFilterPlatformLint().verdict(tc.mql))
		})
	}
}

func TestLintFilterPlatforms_NamesTheOwnerAndTheLine(t *testing.T) {
	b := &Bundle{
		Policies: []*Policy{{
			Uid: "example-policy",
			Groups: []*PolicyGroup{{
				Title: "Tailscale",
				Filters: &Filters{
					Items:       map[string]*Mquery{"0": {Mql: `asset.platform == "tailscale"`}},
					FileContext: FileContext{Line: 7, Column: 9},
				},
			}},
		}},
		Queries: []*Mquery{
			{
				Uid:     "known",
				Filters: &Filters{Items: map[string]*Mquery{"0": {Mql: `asset.platform == "tailscale-org"`}}},
			},
			{
				Uid: "no-filters",
				Mql: `asset.platform == "tailscale"`,
			},
		},
	}

	entries := lintFilterPlatforms(newConf(schema), "test.mql.yaml", b, testCatalog)
	require.Len(t, entries, 1)
	assert.Equal(t, FilterMatchesNoPlatformRuleID, entries[0].RuleID)
	assert.Equal(t, LevelError, entries[0].Level)
	assert.Equal(t, `policy 'example-policy' group 'Tailscale' has a filter with a condition that none of the platforms of the required providers satisfies, so it can never pass: asset.platform == "tailscale" (in: asset.platform == "tailscale")`, entries[0].Message)
	assert.Equal(t, []Location{{File: "test.mql.yaml", Line: 7, Column: 9}}, entries[0].Location)
}

// Each item of a filters list is a filter of its own.
func TestLintFilterPlatforms_OneFindingForEachItem(t *testing.T) {
	b := &Bundle{
		Packs: []*QueryPack{{
			Uid: "example-pack",
			Filters: &Filters{Items: map[string]*Mquery{
				"0": {Mql: `asset.platform == "okta"`},
				"1": {Mql: `asset.platform == "ubuntu"`},
				"2": {Mql: `asset.family.contains("okta")`},
			}},
		}},
	}

	entries := lintFilterPlatforms(newConf(schema), "test.mql.yaml", b, testCatalog)
	require.Len(t, entries, 2)
	assert.Contains(t, entries[0].Message, `query pack 'example-pack' has a filter`)
	assert.Contains(t, entries[0].Message, `can never pass: asset.platform == "okta" (in: `)
	assert.Contains(t, entries[1].Message, `can never pass: asset.family.contains("okta") (in: `)
}

// Without a catalog the rule cannot judge a filter.
func TestLintFilterPlatforms_NoCatalog(t *testing.T) {
	b := &Bundle{
		Queries: []*Mquery{{
			Uid:     "example-check",
			Filters: &Filters{Items: map[string]*Mquery{"0": {Mql: `asset.platform == "tailscale"`}}},
		}},
	}

	assert.Empty(t, lintFilterPlatforms(newConf(schema), "test.mql.yaml", b, nil))
}

// A lint:ignore comment drops the finding, as for each other rule.
func TestLintFilterPlatforms_Ignore(t *testing.T) {
	const data = `policies:
  - uid: example-policy
    name: Example
    version: 1.0.0
    groups:
      - title: Example
        # lint:ignore filter-matches-no-platform the next provider release sets this platform
        filters: asset.platform == "example-platform"
        checks:
          - uid: example-check
queries:
  - uid: example-check
    title: Example
    mql: asset.name != ""
`
	parsed, err := ParseYaml([]byte(data))
	require.NoError(t, err)

	entries := lintFilterPlatforms(newConf(schema), "test.mql.yaml", parsed, testCatalog)
	require.Len(t, entries, 1)
	assert.Empty(t, applyLintIgnores("test.mql.yaml", []byte(data), entries))
}
