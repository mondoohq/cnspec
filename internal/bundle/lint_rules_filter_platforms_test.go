// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
)

// testCatalog has the catalogs of two providers, by provider name.
var testCatalog = map[string]providerCatalog{
	"os": {
		file: "/providers/os/os.json",
		platforms: []*plugin.PlatformInfo{
			{Name: "ubuntu", Family: []string{"debian", "linux", "unix", "os"}, Kind: []string{"baremetal", "container"}},
		},
	},
	"tailscale": {
		file: "/providers/tailscale/tailscale.json",
		platforms: []*plugin.PlatformInfo{
			{Name: "tailscale-org", Family: []string{"tailscale"}, Kind: []string{"api"}, Runtime: []string{"tailscale"}},
			{Name: "tailscale-device", Family: []string{"tailscale"}, Kind: []string{"api"}, Runtime: []string{"tailscale"}},
		},
	},
}

func TestCatalogFieldValues(t *testing.T) {
	assert.Equal(t, map[string]mqlc.FieldValues{
		"asset.platform": {Strings: []string{"ubuntu", "tailscale-org", "tailscale-device"}},
		"asset.family":   {Strings: []string{"debian", "linux", "unix", "os", "tailscale", "tailscale"}},
	}, catalogFieldValues(testCatalog))
}

func TestUnknownValueIn(t *testing.T) {
	conf := newConf(schema)
	limited := conf
	limited.FieldValues = catalogFieldValues(testCatalog)

	cases := []struct {
		name string
		mql  string
		want string
	}{
		{"family used as platform", `asset.platform == "tailscale"`, `"tailscale" is not a value of asset.platform`},
		{"platform used as family", `asset.family.contains("tailscale-org")`, `"tailscale-org" is not a value of asset.family`},
		{"one side of an or", `asset.platform == "tailscale" || asset.platform == "tailscale-org"`, `"tailscale" is not a value of asset.platform`},
		{"in parentheses", `asset.family.contains("linux") && (asset.platform == "ubuntu" || asset.platform == "linux")`, `"linux" is not a value of asset.platform`},
		{"before a resource", `asset.platform == "tailscale" && file("/etc/passwd").exists`, `"tailscale" is not a value of asset.platform`},
		{"after a resource", `file("/etc/passwd").exists && asset.platform == "tailscale"`, `"tailscale" is not a value of asset.platform`},
		{"second statement", "file(\"/etc/passwd\").exists\nasset.platform == \"tailscale\"", `"tailscale" is not a value of asset.platform`},
		{"regular expression that matches nothing", `asset.platform == /^okta/`, `/^okta/ matches no value of asset.platform`},
		{"platform of the catalog", `asset.platform == "tailscale-org"`, ""},
		{"family of the catalog", `asset.family.contains("tailscale")`, ""},
		{"regular expression that matches", `asset.platform == /^tailscale-/`, ""},
		{"a field that the rule does not limit", `asset.platform == "ubuntu" && asset.kind == "made-up"`, ""},
		{"only a resource", `file("/etc/passwd").exists`, ""},
		{"does not compile at all", `asset.platform ==`, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, unknownValueIn(tc.mql, conf, limited))
		})
	}
}

func TestMixedUpHint(t *testing.T) {
	assert.Equal(t,
		`"tailscale" is a family, not a platform: use asset.family.contains("tailscale"), or one of its platforms: tailscale-org, tailscale-device.`,
		mixedUpHint(`"tailscale" is not a value of asset.platform`, testCatalog))
	assert.Equal(t,
		`"ubuntu" is a platform, not a family: use asset.platform == "ubuntu".`,
		mixedUpHint(`"ubuntu" is not a value of asset.family`, testCatalog))
	assert.Equal(t, "", mixedUpHint(`"made-up" is not a value of asset.platform`, testCatalog))
	assert.Equal(t, "", mixedUpHint(`/^okta/ matches no value of asset.platform`, testCatalog))
}

func TestLintFilterPlatforms_NamesTheOwnerAndTheLine(t *testing.T) {
	b := &Bundle{
		Policies: []*Policy{{
			Uid: "example-policy",
			Groups: []*PolicyGroup{{
				Title: "Tailscale",
				Filters: &Filters{
					Items:       map[string]*Mquery{"0": {Mql: `asset.platform == "tailscale" || asset.platform == "tailscale-org"`}},
					FileContext: FileContext{Line: 7, Column: 9},
				},
				Checks: []*Mquery{{Uid: "known"}},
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

	queryProviders := map[string][]string{"known": {"tailscale"}}

	entries := lintFilterPlatforms(newConf(schema), "test.mql.yaml", b, testCatalog, queryProviders)
	require.Len(t, entries, 1)
	assert.Equal(t, FilterMatchesNoPlatformRuleID, entries[0].RuleID)
	assert.Equal(t, LevelError, entries[0].Level)
	assert.Equal(t, "policy 'example-policy' group 'Tailscale' has a filter with a comparison that can never pass: "+
		`"tailscale" is not a value of asset.platform (in: asset.platform == "tailscale" || asset.platform == "tailscale-org"). `+
		`"tailscale" is a family, not a platform: use asset.family.contains("tailscale"), or one of its platforms: tailscale-org, tailscale-device. `+
		"The lint knows the platforms that the installed providers declare, in the field `Platforms` of the config file of each provider, for example /providers/tailscale/tailscale.json. "+
		"If the value is correct, the provider that sets it is not installed, is older than this content, or does not declare it.", entries[0].Message)
	assert.Equal(t, []Location{{File: "test.mql.yaml", Line: 7, Column: 9}}, entries[0].Location)
}

// The finding for the filter of a query names the config files of the
// providers that the MQL of the query reads. A provider without a catalog
// adds no file.
func TestLintFilterPlatforms_NamesTheProvidersOfTheQuery(t *testing.T) {
	b := &Bundle{
		Queries: []*Mquery{{
			Uid:     "example-check",
			Filters: &Filters{Items: map[string]*Mquery{"0": {Mql: `asset.platform == "tailscale"`}}},
			Mql:     `asset.name != ""`,
		}},
	}
	queryProviders := map[string][]string{"example-check": {"core", "tailscale"}}

	entries := lintFilterPlatforms(newConf(schema), "test.mql.yaml", b, testCatalog, queryProviders)
	require.Len(t, entries, 1)
	assert.Contains(t, entries[0].Message, "in the field `Platforms` of the config file of each provider, for example /providers/tailscale/tailscale.json. ")
}

// The finding for the filter of a query pack names the config files of the
// providers that the queries of the pack and of its groups read.
func TestLintFilterPlatforms_NamesTheProvidersOfThePackQueries(t *testing.T) {
	b := &Bundle{
		Packs: []*QueryPack{{
			Uid:     "example-pack",
			Filters: &Filters{Items: map[string]*Mquery{"0": {Mql: `asset.platform == "ubuntuu"`}}},
			Groups:  []*QueryGroup{{Queries: []*Mquery{{Uid: "example-query"}}}},
		}},
	}
	queryProviders := map[string][]string{"example-query": {"core", "os"}}

	entries := lintFilterPlatforms(newConf(schema), "test.mql.yaml", b, testCatalog, queryProviders)
	require.Len(t, entries, 1)
	assert.Contains(t, entries[0].Message, "in the field `Platforms` of the config file of each provider, for example /providers/os/os.json. ")
}

// When no provider of the filter has a catalog, the finding names no file.
func TestLintFilterPlatforms_NoProviderWithACatalog(t *testing.T) {
	b := &Bundle{
		Queries: []*Mquery{{
			Uid:     "example-check",
			Filters: &Filters{Items: map[string]*Mquery{"0": {Mql: `asset.platform == "tailscale"`}}},
			Mql:     `asset.name != ""`,
		}},
	}
	queryProviders := map[string][]string{"example-check": {"core"}}

	entries := lintFilterPlatforms(newConf(schema), "test.mql.yaml", b, testCatalog, queryProviders)
	require.Len(t, entries, 1)
	assert.Contains(t, entries[0].Message, "in the field `Platforms` of the config file of each provider. If the value is correct")
}

// A query with variants has the providers of its variants.
func TestCompiledQueryProviders(t *testing.T) {
	compiled := &policy.Bundle{Queries: []*policy.Mquery{
		{Mrn: "//local.cnspec.io/run/local-execution/queries/example-check", Providers: []string{"core", "tailscale"}},
		{Mrn: "//local.cnspec.io/run/local-execution/queries/example-query"},
		{Mrn: "//local.cnspec.io/run/local-execution/queries/example-parent", Variants: []*policy.ObjectRef{
			{Mrn: "//local.cnspec.io/run/local-execution/queries/example-check"},
			{Mrn: "//local.cnspec.io/run/local-execution/queries/example-os"},
		}},
		{Mrn: "//local.cnspec.io/run/local-execution/queries/example-os", Providers: []string{"os"}},
	}}

	assert.Equal(t, map[string][]string{
		"example-check":  {"core", "tailscale"},
		"example-query":  nil,
		"example-parent": {"core", "tailscale", "os"},
		"example-os":     {"os"},
	}, compiledQueryProviders(compiled))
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

	entries := lintFilterPlatforms(newConf(schema), "test.mql.yaml", b, testCatalog, nil)
	require.Len(t, entries, 2)
	assert.Contains(t, entries[0].Message, `query pack 'example-pack' has a filter`)
	assert.Contains(t, entries[0].Message, `"okta" is not a value of asset.platform`)
	assert.Contains(t, entries[1].Message, `"okta" is not a value of asset.family`)
}

// Without a catalog the rule cannot judge a filter.
func TestLintFilterPlatforms_NoCatalog(t *testing.T) {
	b := &Bundle{
		Queries: []*Mquery{{
			Uid:     "example-check",
			Filters: &Filters{Items: map[string]*Mquery{"0": {Mql: `asset.platform == "tailscale"`}}},
		}},
	}

	assert.Empty(t, lintFilterPlatforms(newConf(schema), "test.mql.yaml", b, nil, nil))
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

	entries := lintFilterPlatforms(newConf(schema), "test.mql.yaml", parsed, testCatalog, nil)
	require.Len(t, entries, 1)
	assert.Empty(t, applyLintIgnores("test.mql.yaml", []byte(data), entries))
}
