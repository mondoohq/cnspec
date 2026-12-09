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

// lintFilterPlatforms compiles each filter of the bundle again, with the
// platform names and the families of the catalog as the only values of
// asset.platform and asset.family. It reports a filter that does not compile
// then: the filter compares the platform or the family with a value that no
// required provider sets, so that comparison can never pass.
//
// A family that is used as a platform is a frequent cause: the tailscale
// provider sets "tailscale-org", "tailscale-device" and "tailscale-user", and
// "tailscale" is only their family, so `asset.platform == "tailscale"` is
// never true.
//
// The catalog is the list of platforms that a provider declares. The compiler
// checks a string and a regular expression that the filter compares the field
// with, and the argument of asset.family.contains.
func lintFilterPlatforms(conf mqlc.CompilerConfig, filename string, b *Bundle, catalogs map[string][]*plugin.PlatformInfo) []*Entry {
	if len(catalogs) == 0 {
		return nil
	}

	limited := conf
	limited.FieldValues = catalogFieldValues(catalogs)
	lint := &filterPlatformLint{
		conf:     conf,
		limited:  limited,
		filename: filename,
		problems: map[string]string{},
	}
	lint.addBundle(b)
	return lint.entries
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

// filterPlatformLint collects the findings of the rule in one bundle.
type filterPlatformLint struct {
	// conf is the compiler config of the bundle.
	conf mqlc.CompilerConfig
	// limited is conf with the values of the catalog for asset.platform and
	// asset.family.
	limited  mqlc.CompilerConfig
	filename string
	// problems has the problem of each filter that was compiled, or "". A
	// bundle repeats the same filter on many checks.
	problems map[string]string
	entries  []*Entry
}

func (l *filterPlatformLint) addBundle(b *Bundle) {
	for _, q := range b.Queries {
		l.addQuery(q)
	}
	for _, p := range b.Policies {
		policy := fmt.Sprintf("policy '%s'", policyDisplayID(p))
		for i, group := range p.Groups {
			l.addFilters(fmt.Sprintf("%s %s", policy, groupDisplay(group.Uid, group.Title, i)), group.Filters)
			l.addQueries(group.Checks)
			l.addQueries(group.Queries)
		}
	}
	for _, pack := range b.Packs {
		queryPack := fmt.Sprintf("query pack '%s'", queryPackDisplayID(pack))
		l.addFilters(queryPack, pack.Filters)
		l.addQueries(pack.Queries)
		for i, group := range pack.Groups {
			l.addFilters(fmt.Sprintf("%s %s", queryPack, groupDisplay(group.Uid, group.Title, i)), group.Filters)
			l.addQueries(group.Queries)
		}
	}
}

func (l *filterPlatformLint) addQueries(queries []*Mquery) {
	for _, q := range queries {
		l.addQuery(q)
	}
}

func (l *filterPlatformLint) addQuery(q *Mquery) {
	if q == nil {
		return
	}
	l.addFilters(fmt.Sprintf("query '%s'", queryDisplayID(q)), q.Filters)
}

// addFilters adds one finding for each filter of the block that has a
// problem. It reads the items in the order of their keys, so that the
// findings have a stable order.
func (l *filterPlatformLint) addFilters(subject string, filters *Filters) {
	if filters == nil {
		return
	}

	for _, key := range slices.Sorted(maps.Keys(filters.Items)) {
		filter := filters.Items[key]
		if filter == nil || filter.Mql == "" {
			continue
		}
		problem := l.problemOf(filter.Mql)
		if problem == "" {
			continue
		}
		l.entries = append(l.entries, &Entry{
			RuleID:   FilterMatchesNoPlatformRuleID,
			Level:    LevelError,
			Message:  fmt.Sprintf("%s has a filter with a comparison that can never pass, because none of the required providers sets this value: %s (in: %s)", subject, problem, strings.Join(strings.Fields(filter.Mql), " ")),
			Location: []Location{{File: l.filename, Line: filters.FileContext.Line, Column: filters.FileContext.Column}},
		})
	}
}

// problemOf returns the problem of the filter, or "". It compiles each filter
// one time.
func (l *filterPlatformLint) problemOf(mql string) string {
	if problem, ok := l.problems[mql]; ok {
		return problem
	}
	problem := l.compileProblem(mql)
	l.problems[mql] = problem
	return problem
}

// compileProblem returns the error of the compile with the values of the
// catalog. A filter that does not compile without them either has no problem
// here: bundle-compile-error reports it.
func (l *filterPlatformLint) compileProblem(mql string) string {
	_, err := mqlc.Compile(mql, nil, l.limited)
	if err == nil {
		return ""
	}
	if _, plainErr := mqlc.Compile(mql, nil, l.conf); plainErr != nil {
		return ""
	}
	return strings.ReplaceAll(err.Error(), "failed to compile: ", "")
}
