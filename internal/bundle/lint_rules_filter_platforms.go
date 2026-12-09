// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"

	"go.mondoo.com/mql/platforms"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
)

const (
	// FilterUnknownPlatformRuleID is for a filter that compares
	// asset.platform with a name that no provider sets.
	FilterUnknownPlatformRuleID = "filter-unknown-platform"

	// FilterUnknownFamilyRuleID is for a filter that looks in asset.family
	// for a family that no provider sets.
	FilterUnknownFamilyRuleID = "filter-unknown-family"
)

// The rule matches the text of a filter with these expressions. It does not
// parse the MQL.
var (
	// comparedPlatformName matches asset.platform == "x" and != "x".
	comparedPlatformName = regexp.MustCompile(`asset\.platform\s*[=!]=\s*["']([^"']*)["']`)
	// containedFamily matches asset.family.contains("x").
	containedFamily = regexp.MustCompile(`asset\.family\.contains\(\s*["']([^"']*)["']\s*\)`)
)

// lintFilterPlatforms reports each filter that compares asset.platform, by ==
// or by !=, with a name that no provider sets, and each filter that looks for
// a family that no provider sets with asset.family.contains("x").
//
// Such a condition is never true, so the filter does not select the assets
// that its author expected. A family is a frequent cause: the tailscale
// provider sets "tailscale-org", "tailscale-device" and "tailscale-user", and
// "tailscale" is only their family, so `asset.platform == "tailscale"`
// selects no asset.
//
// The names and the families are the generated platform lists of the
// providers of the mql repository, at the mql version of this build, and the
// lists in more. The rule does not judge a filter that reads the platform or
// the family in another form, for example with a regular expression.
func lintFilterPlatforms(filename string, b *Bundle, more []plugin.PlatformList) []*Entry {
	lists, err := platforms.All()
	if err != nil {
		return []*Entry{{
			RuleID:   BundleInvalidRuleID,
			Level:    LevelError,
			Message:  "Could not read the platform lists of the providers: " + err.Error(),
			Location: []Location{{File: filename, Line: 1, Column: 1}},
		}}
	}

	lists = slices.Concat(lists, more)
	lint := &filterPlatformLint{
		filename: filename,
		names:    platforms.Names(lists),
		families: platforms.Families(lists),
	}
	lint.addBundle(b)
	return lint.entries
}

// ReadPlatformLists reads platform list files. Each file is the generated
// file resources/<provider>.platforms.json of one provider.
func ReadPlatformLists(files []string) ([]plugin.PlatformList, error) {
	lists := make([]plugin.PlatformList, len(files))
	for i, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &lists[i]); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
	}
	return lists, nil
}

// filterPlatformLint collects the findings of the rule in one bundle.
type filterPlatformLint struct {
	filename string
	// names are the platform names that a provider sets.
	names []string
	// families are the families that a provider sets.
	families []string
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

// addFilters adds one finding for each unknown platform name and each unknown
// family in a filters block. It reads the items in the order of their keys,
// so that the findings have a stable order.
func (l *filterPlatformLint) addFilters(subject string, filters *Filters) {
	if filters == nil {
		return
	}

	var names, families []string
	for _, key := range slices.Sorted(maps.Keys(filters.Items)) {
		filter := filters.Items[key]
		if filter == nil {
			continue
		}
		names = append(names, quotedValues(comparedPlatformName, filter.Mql)...)
		families = append(families, quotedValues(containedFamily, filter.Mql)...)
	}

	loc := []Location{{File: l.filename, Line: filters.FileContext.Line, Column: filters.FileContext.Column}}
	for _, name := range sortedUnique(names) {
		if slices.Contains(l.names, name) {
			continue
		}
		l.entries = append(l.entries, &Entry{
			RuleID:   FilterUnknownPlatformRuleID,
			Level:    LevelError,
			Message:  fmt.Sprintf("%s compares asset.platform with %q in its filters, and no provider sets this platform. Use a platform that a provider sets, or asset.family.contains(...) for a family", subject, name),
			Location: loc,
		})
	}
	for _, family := range sortedUnique(families) {
		if slices.Contains(l.families, family) {
			continue
		}
		l.entries = append(l.entries, &Entry{
			RuleID:   FilterUnknownFamilyRuleID,
			Level:    LevelError,
			Message:  fmt.Sprintf("%s looks for the family %q in its filters, and no provider sets this family", subject, family),
			Location: loc,
		})
	}
}

// quotedValues returns the quoted string of each match of the expression in
// the filter.
func quotedValues(expression *regexp.Regexp, filter string) []string {
	var values []string
	for _, match := range expression.FindAllStringSubmatch(filter, -1) {
		values = append(values, match[1])
	}
	return values
}

func sortedUnique(values []string) []string {
	slices.Sort(values)
	return slices.Compact(values)
}
