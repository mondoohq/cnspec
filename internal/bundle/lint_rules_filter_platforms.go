// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
)

// FilterMatchesNoPlatformRuleID is for a filter that compares the platform or
// the family of the asset with a value that no installed provider sets.
const FilterMatchesNoPlatformRuleID = "filter-matches-no-platform"

// providerCatalog is the platform catalog of one installed provider.
type providerCatalog struct {
	// file is the config file of the provider. Its field `Platforms` is the
	// catalog.
	file      string
	platforms []*plugin.PlatformInfo
}

// lintFilterPlatforms reports each filter that compares asset.platform or
// asset.family with a value that none of the installed providers sets. Such a
// comparison can never pass.
//
// A family that is used as a platform is a frequent cause: the tailscale
// provider sets "tailscale-org", "tailscale-device" and "tailscale-user", and
// "tailscale" is only their family, so `asset.platform == "tailscale"` is
// never true.
//
// How it works:
//  1. catalogs has the platforms that each installed provider declares. The
//     lint installs the providers that a bundle requires before it compiles
//     the bundle, so these are the providers of the compile.
//  2. The rule gives their names and families to the compiler as the only
//     values of asset.platform and asset.family.
//  3. It compiles each filter with that limit. The compiler fails a filter
//     that uses another value, and the rule reports the compiler's message.
//
// queryProviders has the providers that the MQL of each query reads, by the
// UID of the query. A finding names the config files of the providers of its
// filter (see filterBlock.providers).
func lintFilterPlatforms(conf mqlc.CompilerConfig, filename string, b *Bundle, catalogs map[string]providerCatalog, queryProviders map[string][]string) []*Entry {
	if len(catalogs) == 0 {
		return nil
	}
	limited := conf
	limited.FieldValues = catalogFieldValues(catalogs)

	var entries []*Entry
	for _, block := range filterBlocksOf(b, queryProviders) {
		for _, mql := range block.mql {
			problem := unknownValueIn(mql, conf, limited)
			if problem == "" {
				continue
			}
			entries = append(entries, &Entry{
				RuleID:   FilterMatchesNoPlatformRuleID,
				Level:    LevelError,
				Message:  unknownValueMessage(block.owner, problem, mql, catalogs, catalogFiles(catalogs, block.providers)),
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

// unknownValueMessage returns the text of a finding. It has the message of
// the compiler, a hint when a family and a platform are mixed up, and the
// place where the platforms of the installed providers are. files are the
// config files of the providers of the filter, and the text names them as
// examples of that place.
func unknownValueMessage(owner string, problem string, mql string, catalogs map[string]providerCatalog, files []string) string {
	message := fmt.Sprintf("%s has a filter with a comparison that can never pass: %s (in: %s).", owner, problem, strings.Join(strings.Fields(mql), " "))
	if hint := mixedUpHint(problem, catalogs); hint != "" {
		message += " " + hint
	}
	message += " The lint knows the platforms that the installed providers declare, in the field `Platforms` of the config file of each provider"
	if len(files) > 0 {
		message += ", for example " + strings.Join(files, ", ")
	}
	return message + ". If the value is correct, the provider that sets it is not installed, is older than this content, or does not declare it."
}

// unknownValue matches the message of the compiler for a string that is not a
// value of asset.platform or asset.family.
var unknownValue = regexp.MustCompile(`^"(.*)" is not a value of asset\.(platform|family)$`)

// mixedUpHint returns a hint when the filter uses a family as a platform, or
// a platform as a family. It returns "" for each other problem.
func mixedUpHint(problem string, catalogs map[string]providerCatalog) string {
	match := unknownValue.FindStringSubmatch(problem)
	if match == nil {
		return ""
	}
	value, field := match[1], match[2]

	var platforms []string
	for _, provider := range slices.Sorted(maps.Keys(catalogs)) {
		for _, entry := range catalogs[provider].platforms {
			if field == "platform" && slices.Contains(entry.Family, value) {
				platforms = append(platforms, entry.Name)
			}
			if field == "family" && entry.Name == value {
				return fmt.Sprintf("%q is a platform, not a family: use asset.platform == %q.", value, value)
			}
		}
	}
	if len(platforms) == 0 {
		return ""
	}
	return fmt.Sprintf("%q is a family, not a platform: use asset.family.contains(%q), or one of its platforms: %s.", value, value, strings.Join(platforms, ", "))
}

// catalogFiles returns the config files of the providers that have a
// catalog, in the order of the providers. A provider without a catalog, such
// as core, adds no file.
func catalogFiles(catalogs map[string]providerCatalog, providers []string) []string {
	var files []string
	for _, provider := range providers {
		if catalog, ok := catalogs[provider]; ok {
			files = append(files, catalog.file)
		}
	}
	return files
}

// compiledQueryProviders returns the providers that the MQL of each query
// of the compiled bundle reads, by the UID of the query. The compile records
// them on each query. The compiled bundle names a query by MRN, and the last
// part of that MRN is the UID.
func compiledQueryProviders(compiled *policy.Bundle) map[string][]string {
	res := map[string][]string{}
	for _, q := range compiled.Queries {
		res[path.Base(q.Mrn)] = q.Providers
	}
	return res
}

// requiredProviders returns the names of the providers in a `require` list.
// A requirement names its provider, or it has the ID of the provider.
func requiredProviders(require []*Requirement) []string {
	var res []string
	for _, r := range require {
		name := r.Provider
		if name == "" && r.Id != "" {
			name = path.Base(r.Id)
		}
		if name != "" {
			res = append(res, name)
		}
	}
	return res
}

// filterBlock is one `filters:` block of a bundle.
type filterBlock struct {
	// owner names what has the block, for a message: "query 'x'" or
	// "policy 'x' group 'y'".
	owner string
	// providers are the providers whose platforms the filters select, so a
	// finding names their config files: the providers that the MQL of a
	// query reads, or the providers that a policy or a query pack requires
	// for the filters of its groups and of itself.
	providers []string
	// mql has the MQL of each item of the block, in the order of the item
	// keys. Each item is a filter of its own.
	mql    []string
	line   int
	column int
}

// filterBlocksOf returns each `filters:` block of the bundle: of the queries,
// of the policy groups and their checks and queries, and of the query packs,
// their queries and their groups.
func filterBlocksOf(b *Bundle, queryProviders map[string][]string) []filterBlock {
	var blocks []filterBlock
	blocks = appendQueryBlocks(blocks, b.Queries, queryProviders)
	for _, p := range b.Policies {
		policy := fmt.Sprintf("policy '%s'", policyDisplayID(p))
		require := requiredProviders(p.Require)
		for i, group := range p.Groups {
			blocks = appendBlock(blocks, fmt.Sprintf("%s %s", policy, groupDisplay(group.Uid, group.Title, i)), require, group.Filters)
			blocks = appendQueryBlocks(blocks, group.Checks, queryProviders)
			blocks = appendQueryBlocks(blocks, group.Queries, queryProviders)
		}
	}
	for _, pack := range b.Packs {
		queryPack := fmt.Sprintf("query pack '%s'", queryPackDisplayID(pack))
		require := requiredProviders(pack.Require)
		blocks = appendBlock(blocks, queryPack, require, pack.Filters)
		blocks = appendQueryBlocks(blocks, pack.Queries, queryProviders)
		for i, group := range pack.Groups {
			blocks = appendBlock(blocks, fmt.Sprintf("%s %s", queryPack, groupDisplay(group.Uid, group.Title, i)), require, group.Filters)
			blocks = appendQueryBlocks(blocks, group.Queries, queryProviders)
		}
	}
	return blocks
}

func appendQueryBlocks(blocks []filterBlock, queries []*Mquery, queryProviders map[string][]string) []filterBlock {
	for _, q := range queries {
		if q != nil {
			blocks = appendBlock(blocks, fmt.Sprintf("query '%s'", queryDisplayID(q)), queryProviders[lastPartOf(q.Uid, q.Mrn)], q.Filters)
		}
	}
	return blocks
}

func appendBlock(blocks []filterBlock, owner string, providers []string, filters *Filters) []filterBlock {
	if filters == nil {
		return blocks
	}
	block := filterBlock{owner: owner, providers: providers, line: filters.FileContext.Line, column: filters.FileContext.Column}
	for _, key := range slices.Sorted(maps.Keys(filters.Items)) {
		if item := filters.Items[key]; item != nil && item.Mql != "" {
			block.mql = append(block.mql, item.Mql)
		}
	}
	return append(blocks, block)
}

// catalogFieldValues returns the values that the catalogs allow for
// asset.platform and asset.family. The order of the values has no meaning.
func catalogFieldValues(catalogs map[string]providerCatalog) map[string]mqlc.FieldValues {
	var names, families []string
	for _, provider := range slices.Sorted(maps.Keys(catalogs)) {
		for _, entry := range catalogs[provider].platforms {
			names = append(names, entry.Name)
			families = append(families, entry.Family...)
		}
	}
	return map[string]mqlc.FieldValues{
		"asset.platform": {Strings: names},
		"asset.family":   {Strings: families},
	}
}

// installedProviderPlatforms returns the platform catalog of each installed
// provider that declares one, by the name of the provider. These are the
// providers whose schema the bundle is compiled with.
func installedProviderPlatforms() map[string]providerCatalog {
	installed, err := providers.ListActive()
	if err != nil {
		return nil
	}

	catalogs := map[string]providerCatalog{}
	for _, provider := range installed {
		if len(provider.Platforms) == 0 {
			continue
		}
		catalogs[provider.Name] = providerCatalog{
			file:      filepath.Join(provider.Path, provider.Name+".json"),
			platforms: provider.Platforms,
		}
	}
	return catalogs
}
