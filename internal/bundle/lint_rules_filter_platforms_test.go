// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
)

func TestLintFilterPlatforms_UnknownPlatform(t *testing.T) {
	b := &Bundle{
		Policies: []*Policy{{
			Uid: "example-policy",
			Groups: []*PolicyGroup{{
				Title: "Tailscale",
				Filters: &Filters{
					Items:       map[string]*Mquery{"0": {Mql: `asset.platform == "tailscale" || asset.platform == "tailscale-org"`}},
					FileContext: FileContext{Line: 7, Column: 9},
				},
			}},
		}},
	}

	entries := lintFilterPlatforms("test.mql.yaml", b, nil)
	require.Len(t, entries, 1)
	assert.Equal(t, FilterUnknownPlatformRuleID, entries[0].RuleID)
	assert.Equal(t, LevelError, entries[0].Level)
	assert.Equal(t, `policy 'example-policy' group 'Tailscale' compares asset.platform with "tailscale" in its filters, and no provider sets this platform. Use a platform that a provider sets, or asset.family.contains(...) for a family`, entries[0].Message)
	assert.Equal(t, []Location{{File: "test.mql.yaml", Line: 7, Column: 9}}, entries[0].Location)
}

func TestLintFilterPlatforms_UnknownFamily(t *testing.T) {
	b := &Bundle{
		Queries: []*Mquery{{
			Uid: "example-check",
			Mql: `asset.family.contains("this-is-a-check-and-is-not-read")`,
			Filters: &Filters{
				Items:       map[string]*Mquery{"0": {Mql: `asset.family.contains("tailscale-org") && asset.family.contains('linux')`}},
				FileContext: FileContext{Line: 12, Column: 5},
			},
		}},
	}

	entries := lintFilterPlatforms("test.mql.yaml", b, nil)
	require.Len(t, entries, 1)
	assert.Equal(t, FilterUnknownFamilyRuleID, entries[0].RuleID)
	assert.Equal(t, LevelError, entries[0].Level)
	assert.Equal(t, `query 'example-check' looks for the family "tailscale-org" in its filters, and no provider sets this family`, entries[0].Message)
	assert.Equal(t, []Location{{File: "test.mql.yaml", Line: 12, Column: 5}}, entries[0].Location)
}

func TestLintFilterPlatforms_QueryPack(t *testing.T) {
	b := &Bundle{
		Packs: []*QueryPack{{
			Uid: "example-pack",
			Filters: &Filters{
				Items: map[string]*Mquery{"0": {Mql: `asset.platform != "okta"`}},
			},
			Groups: []*QueryGroup{{
				Title: "Hosts",
				Filters: &Filters{
					Items: map[string]*Mquery{"0": {Mql: `asset.family.contains("okta-org")`}},
				},
			}},
		}},
	}

	entries := lintFilterPlatforms("test.mql.yaml", b, nil)
	require.Len(t, entries, 2)
	assert.Equal(t, FilterUnknownPlatformRuleID, entries[0].RuleID)
	assert.Contains(t, entries[0].Message, `query pack 'example-pack' compares asset.platform with "okta"`)
	assert.Equal(t, FilterUnknownFamilyRuleID, entries[1].RuleID)
	assert.Contains(t, entries[1].Message, `query pack 'example-pack' group 'Hosts' looks for the family "okta-org"`)
}

func TestLintFilterPlatforms_KnownAndNotJudged(t *testing.T) {
	b := &Bundle{
		Queries: []*Mquery{
			{
				Uid: "known",
				Filters: &Filters{Items: map[string]*Mquery{
					"0": {Mql: `asset.platform == "ubuntu" && asset.family.contains("linux")`},
					"1": {Mql: `asset.platform == 'tailscale-device'`},
				}},
			},
			{
				// The rule does not judge these forms.
				Uid: "not-judged",
				Filters: &Filters{Items: map[string]*Mquery{
					"0": {Mql: `asset.platform == /^tailscale/`},
					"1": {Mql: `asset.platform.contains("tailscale")`},
					"2": {Mql: `asset.family.contains(/tail|scale/)`},
				}},
			},
			{
				Uid: "no-filters",
				Mql: `asset.platform == "tailscale"`,
			},
		},
	}

	assert.Empty(t, lintFilterPlatforms("test.mql.yaml", b, nil))
}

func TestLintFilterPlatforms_SameNameInTwoItems(t *testing.T) {
	b := &Bundle{
		Queries: []*Mquery{{
			Uid: "two-items",
			Filters: &Filters{Items: map[string]*Mquery{
				"0": {Mql: `asset.platform == "kubernetes"`},
				"1": {Mql: `asset.platform == "kubernetes" || asset.platform == "k8s-cluster"`},
			}},
		}},
	}

	entries := lintFilterPlatforms("test.mql.yaml", b, nil)
	require.Len(t, entries, 1)
	assert.Contains(t, entries[0].Message, `"kubernetes"`)
}

// A lint:ignore comment drops the finding, as for each other rule.
func TestLintFilterPlatforms_Ignore(t *testing.T) {
	const data = `policies:
  - uid: example-policy
    name: Example
    version: 1.0.0
    groups:
      - title: Example
        # lint:ignore filter-unknown-platform the provider of this platform is not in the mql repository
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

	entries := lintFilterPlatforms("test.mql.yaml", parsed, nil)
	require.Len(t, entries, 1)
	assert.Empty(t, applyLintIgnores("test.mql.yaml", []byte(data), entries))
}

// The lists of the lint options add platforms and families to those of the
// mql providers.
func TestLintFilterPlatforms_MoreLists(t *testing.T) {
	b := &Bundle{
		Queries: []*Mquery{{
			Uid: "example-check",
			Filters: &Filters{Items: map[string]*Mquery{
				"0": {Mql: `asset.platform == "example-os" && asset.family.contains("example")`},
				"1": {Mql: `asset.platform == "ubuntu" || asset.platform == "example-device"`},
			}},
		}},
	}
	more := []plugin.PlatformList{{
		Provider:  "example",
		Platforms: []*plugin.PlatformInfo{{Name: "example-os", Family: []string{"example"}}},
	}}

	entries := lintFilterPlatforms("test.mql.yaml", b, more)
	require.Len(t, entries, 1)
	assert.Contains(t, entries[0].Message, `"example-device"`)
}

func TestReadPlatformLists(t *testing.T) {
	lists, err := ReadPlatformLists([]string{"testdata/platform-lists/example.platforms.json"})
	require.NoError(t, err)
	assert.Equal(t, []plugin.PlatformList{{
		Provider: "example",
		Platforms: []*plugin.PlatformInfo{
			{Name: "example-os", Title: "Example OS", Family: []string{"example"}, Kind: []string{"api"}, Runtime: []string{"example"}},
		},
	}}, lists)
}

func TestReadPlatformLists_NotAList(t *testing.T) {
	_, err := ReadPlatformLists([]string{"testdata/lint-ignore.mql.yaml"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "testdata/lint-ignore.mql.yaml: ")
}
