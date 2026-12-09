// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
)

// testCatalog has a platform with two kinds and no runtime, as an OS
// platform, and two platforms with one kind and one runtime, as an API.
var testCatalog = []*plugin.PlatformInfo{
	{Name: "ubuntu", Family: []string{"debian", "linux", "unix", "os"}, Kind: []string{"baremetal", "container"}},
	{Name: "tailscale-org", Family: []string{"tailscale"}, Kind: []string{"api"}, Runtime: []string{"tailscale"}},
	{Name: "tailscale-device", Family: []string{"tailscale"}, Kind: []string{"api"}, Runtime: []string{"tailscale"}},
}

func TestFilterSelectsAnAsset(t *testing.T) {
	cases := []struct {
		name string
		mql  string
		want bool
	}{
		{"platform of the catalog", `asset.platform == "tailscale-org"`, true},
		{"family used as platform", `asset.platform == "tailscale"`, false},
		{"family of the catalog", `asset.family.contains("tailscale")`, true},
		{"platform used as family", `asset.family.contains("tailscale-org")`, false},
		{"one side of an or is in the catalog", `asset.platform == "tailscale" || asset.platform == "tailscale-org"`, true},
		{"name and family of different entries", `asset.platform == "ubuntu" && asset.family.contains("tailscale")`, false},
		{"name and family of one entry", `asset.platform == "ubuntu" && asset.family.contains("linux")`, true},
		{"regular expression that matches", `asset.platform == /^tailscale-/`, true},
		{"regular expression that matches nothing", `asset.platform == /^okta/`, false},
		{"kind of the entry", `asset.platform == "ubuntu" && asset.kind == "container"`, true},
		{"kind of another entry", `asset.platform == "ubuntu" && asset.kind == "api"`, false},
		{"runtime of the entry", `asset.platform == "tailscale-org" && asset.runtime == "tailscale"`, true},
		{"runtime that the entry does not declare", `asset.platform == "ubuntu" && asset.runtime == "docker-container"`, true},
		{"two statements, the second is false", "asset.family.contains(\"tailscale\")\nasset.kind == \"baremetal\"", false},
		{"two statements, both are true", "asset.family.contains(\"tailscale\")\nasset.kind == \"api\"", true},
		{"not equal", `asset.platform != "tailscale"`, true},
		{"unknown platform and a field that is not in the catalog", `asset.platform == "tailscale" && asset.version == "1"`, false},
		{"known platform and a field that is not in the catalog", `asset.platform == "ubuntu" && asset.version == "24.04"`, true},
		{"only a field that is not in the catalog", `asset.version == "24.04"`, true},
		{"another resource", `mondoo.version != ""`, true},
		{"unknown platform and a resource", `asset.platform == "tailscale" && file("/etc/passwd").exists`, false},
		{"known platform and a resource", `asset.platform == "ubuntu" && file("/etc/passwd").exists`, true},
		// The left side of && has no result, and MQL then gives no result for
		// the whole expression.
		{"resource first, then an unknown platform", `file("/etc/passwd").exists && asset.platform == "tailscale"`, true},
		{"unknown platform or a resource", `asset.platform == "tailscale" || file("/etc/passwd").exists`, true},
		{"two statements: unknown platform, then a resource", "asset.platform == \"tailscale\"\nfile(\"/etc/passwd\").exists", false},
		{"two statements: a resource, then an unknown platform", "file(\"/etc/passwd\").exists\nasset.platform == \"tailscale\"", false},
		{"two statements: known platform, then a resource", "asset.platform == \"ubuntu\"\nfile(\"/etc/passwd\").exists", true},
		{"does not compile", `asset.platform ==`, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lint := &filterPlatformLint{conf: newConf(schema), assets: catalogAssets(testCatalog), selects: map[string]bool{}}
			assert.Equal(t, tc.want, lint.selectsAnAsset(tc.mql))
		})
	}
}

func TestCatalogAssets(t *testing.T) {
	assert.Equal(t, []catalogAsset{
		{"platform": "ubuntu", "family": []any{"debian", "linux", "unix", "os"}, "kind": "baremetal"},
		{"platform": "ubuntu", "family": []any{"debian", "linux", "unix", "os"}, "kind": "container"},
		{"platform": "tailscale-org", "family": []any{"tailscale"}, "kind": "api", "runtime": "tailscale"},
		{"platform": "tailscale-device", "family": []any{"tailscale"}, "kind": "api", "runtime": "tailscale"},
	}, catalogAssets(testCatalog))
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
	assert.Equal(t, `policy 'example-policy' group 'Tailscale' has a filter that selects none of the platforms that the required providers can set on an asset, so it never applies: asset.platform == "tailscale"`, entries[0].Message)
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
	assert.Contains(t, entries[0].Message, `asset.platform == "okta"`)
	assert.Contains(t, entries[1].Message, `asset.family.contains("okta")`)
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
