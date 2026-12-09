// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
)

// FilterMatchesNoPlatformRuleID is for a filter that compares the platform or
// the family of the asset with a value that no required provider sets.
const FilterMatchesNoPlatformRuleID = "filter-matches-no-platform"

// lintFilterPlatforms reports each filter that compares asset.platform or
// asset.family with a value that none of the required providers sets. Such a
// comparison can never pass.
//
// A family that is used as a platform is a frequent cause: the tailscale
// provider sets "tailscale-org", "tailscale-device" and "tailscale-user", and
// "tailscale" is only their family, so `asset.platform == "tailscale"` is
// never true.
//
// How it works:
//  1. catalogs has the platforms that each required provider declares.
//  2. The rule gives their names and families to the compiler as the only
//     values of asset.platform and asset.family.
//  3. It compiles each filter with that limit. The compiler fails a filter
//     that uses another value, and the rule reports the compiler's message.
func lintFilterPlatforms(conf mqlc.CompilerConfig, filename string, b *Bundle, catalogs map[string][]*plugin.PlatformInfo) []*Entry {
	if len(catalogs) == 0 {
		return nil
	}
	limited := conf
	limited.FieldValues = catalogFieldValues(catalogs)

	var entries []*Entry
	for _, block := range filterBlocksOf(b) {
		for _, mql := range block.mql {
			problem := unknownValueIn(mql, conf, limited)
			if problem == "" {
				continue
			}
			entries = append(entries, &Entry{
				RuleID:   FilterMatchesNoPlatformRuleID,
				Level:    LevelError,
				Message:  fmt.Sprintf("%s has a filter with a comparison that can never pass, because none of the required providers sets this value: %s (in: %s)", block.owner, problem, strings.Join(strings.Fields(mql), " ")),
				Location: []Location{{File: filename, Line: block.line, Column: block.column}},
			})
		}
	}
	return entries
}

// unknownValueIn returns the message of the compiler when the filter compiles
// with conf and does not compile with limited: it uses a value that the limit
// does not have. It returns "" for each other filter. A filter that does not
// compile with conf either is left to bundle-compile-error.
func unknownValueIn(mql string, conf mqlc.CompilerConfig, limited mqlc.CompilerConfig) string {
	_, err := mqlc.Compile(mql, nil, limited)
	if err == nil {
		return ""
	}
	if _, plainErr := mqlc.Compile(mql, nil, conf); plainErr != nil {
		return ""
	}
	return strings.ReplaceAll(err.Error(), "failed to compile: ", "")
}

// filterBlock is one `filters:` block of a bundle.
type filterBlock struct {
	// owner names what has the block, for a message: "query 'x'" or
	// "policy 'x' group 'y'".
	owner string
	// mql has the MQL of each item of the block, in the order of the item
	// keys. Each item is a filter of its own.
	mql    []string
	line   int
	column int
}

// filterBlocksOf returns each `filters:` block of the bundle: of the queries,
// of the policy groups and their checks and queries, and of the query packs,
// their queries and their groups.
func filterBlocksOf(b *Bundle) []filterBlock {
	var blocks []filterBlock
	blocks = appendQueryBlocks(blocks, b.Queries)
	for _, p := range b.Policies {
		policy := fmt.Sprintf("policy '%s'", policyDisplayID(p))
		for i, group := range p.Groups {
			blocks = appendBlock(blocks, fmt.Sprintf("%s %s", policy, groupDisplay(group.Uid, group.Title, i)), group.Filters)
			blocks = appendQueryBlocks(blocks, group.Checks)
			blocks = appendQueryBlocks(blocks, group.Queries)
		}
	}
	for _, pack := range b.Packs {
		queryPack := fmt.Sprintf("query pack '%s'", queryPackDisplayID(pack))
		blocks = appendBlock(blocks, queryPack, pack.Filters)
		blocks = appendQueryBlocks(blocks, pack.Queries)
		for i, group := range pack.Groups {
			blocks = appendBlock(blocks, fmt.Sprintf("%s %s", queryPack, groupDisplay(group.Uid, group.Title, i)), group.Filters)
			blocks = appendQueryBlocks(blocks, group.Queries)
		}
	}
	return blocks
}

func appendQueryBlocks(blocks []filterBlock, queries []*Mquery) []filterBlock {
	for _, q := range queries {
		if q != nil {
			blocks = appendBlock(blocks, fmt.Sprintf("query '%s'", queryDisplayID(q)), q.Filters)
		}
	}
	return blocks
}

func appendBlock(blocks []filterBlock, owner string, filters *Filters) []filterBlock {
	if filters == nil {
		return blocks
	}
	block := filterBlock{owner: owner, line: filters.FileContext.Line, column: filters.FileContext.Column}
	for _, key := range slices.Sorted(maps.Keys(filters.Items)) {
		if item := filters.Items[key]; item != nil && item.Mql != "" {
			block.mql = append(block.mql, item.Mql)
		}
	}
	return append(blocks, block)
}

// providersNamedInFilters returns the required providers that a filter of the
// bundle names a platform or a family of: without the catalog of such a
// provider, the filter has a comparison that can never pass. Such a provider
// is the provider of the assets that the bundle is for, also when no MQL of
// the bundle reads its resources.
func providersNamedInFilters(conf mqlc.CompilerConfig, b *Bundle, catalogs map[string][]*plugin.PlatformInfo) []string {
	var named []string
	for _, provider := range slices.Sorted(maps.Keys(catalogs)) {
		others := maps.Clone(catalogs)
		delete(others, provider)
		if len(lintFilterPlatforms(conf, "", b, others)) != 0 {
			named = append(named, provider)
		}
	}
	return named
}

// catalogFieldValues returns the values that the catalogs allow for
// asset.platform and asset.family. The order of the values has no meaning.
func catalogFieldValues(catalogs map[string][]*plugin.PlatformInfo) map[string]mqlc.FieldValues {
	var names, families []string
	for _, provider := range slices.Sorted(maps.Keys(catalogs)) {
		for _, entry := range catalogs[provider] {
			names = append(names, entry.Name)
			families = append(families, entry.Family...)
		}
	}
	return map[string]mqlc.FieldValues{
		"asset.platform": {Strings: names},
		"asset.family":   {Strings: families},
	}
}

// requiredProviderPlatforms returns the platform catalog of each provider that
// the policies and query packs of the bundle require, by the name of the
// provider. It reads them from the installed providers. It returns nothing
// when the bundle requires no provider, or when one of them is not installed
// or declares no platforms: the rule cannot judge a filter without the full
// catalog.
func requiredProviderPlatforms(b *policy.Bundle) map[string][]*plugin.PlatformInfo {
	installed, err := providers.ListActive()
	if err != nil {
		return nil
	}

	var requires []*policy.Requirement
	for _, p := range b.Policies {
		requires = append(requires, p.Require...)
	}
	for _, pack := range b.Packs {
		requires = append(requires, pack.Require...)
	}

	catalogs := map[string][]*plugin.PlatformInfo{}
	for _, require := range requires {
		if require.Provider == "" {
			continue
		}
		provider := installed.Lookup(providers.ProviderLookup{ID: require.Id, ProviderName: require.Provider})
		if provider == nil || len(provider.Platforms) == 0 {
			return nil
		}
		catalogs[require.Provider] = provider.Platforms
	}
	return catalogs
}
