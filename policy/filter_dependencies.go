// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/rs/zerolog/log"
)

// An asset filter can depend on other asset filters: the filter of a check or
// query only matters when a filter of its group matches, because the resolver
// looks at a group's checks and queries only after the group itself matched.
//
// GetPolicyFiltersV2 reports these dependencies next to the filters. A client
// evaluates a dependent filter only when one of the filters it depends on
// matched (see executor.ExecuteFilterQueriesWithDependencies).
//
// The list of dependencies is best effort. A filter that is evaluated without
// need costs time and changes nothing: the resolver ignores it. A filter that
// is listed as dependent by mistake hides a policy from the asset. So whenever
// a dependency cannot be determined reliably here, the filter is
// unconditional.

// AssetFilterDependencies returns the dependencies between the given computed
// asset filters of a policy in this bundle: each filter that is only used as
// the filter of checks and queries inside groups with filters, with the code
// IDs of those group filters. It looks at every policy in the bundle, so the
// bundle must hold the policy and all policies it depends on, each with its
// computed filters.
//
// A filter without an entry is unconditional. When a variant of a query
// cannot be looked up, the uses of its filters are not all known, so no
// dependencies are returned at all.
func (b *Bundle) AssetFilterDependencies(ctx context.Context, computed *Filters) []*FilterDependency {
	queries := newBundleQueries(b.Queries)

	open := newOpenPolicies(b.Policies, queries.lookup)

	all := filterDependencies{}
	for _, p := range b.Policies {
		if err := all.addPolicy(ctx, p, queries.lookup, open); err != nil {
			log.Debug().Err(err).Str("policy", p.Mrn).
				Msg("cannot determine the dependencies between asset filters, every filter is unconditional")
			return nil
		}
	}
	return all.among(codeIDs(computed))
}

// bundleQueries are the queries of a bundle by MRN.
type bundleQueries map[string]*Mquery

func newBundleQueries(queries []*Mquery) bundleQueries {
	res := make(bundleQueries, len(queries))
	for _, q := range queries {
		res[q.Mrn] = q
	}
	return res
}

func (q bundleQueries) lookup(_ context.Context, mrn string) (*Mquery, error) {
	query, ok := q[mrn]
	if !ok {
		return nil, ErrQueryNotFound
	}
	return query, nil
}

// queryLookup finds a query by MRN. It returns ErrQueryNotFound when there is
// no such query.
type queryLookup func(ctx context.Context, mrn string) (*Mquery, error)

// codeIDs returns the code IDs of the given filters (or nil) as a set.
func codeIDs(filters *Filters) map[string]struct{} {
	res := make(map[string]struct{}, len(filters.GetItems()))
	for _, f := range filters.GetItems() {
		res[f.CodeId] = struct{}{}
	}
	return res
}

func allIn(codeIDs map[string]struct{}, other map[string]struct{}) bool {
	for k := range codeIDs {
		if _, ok := other[k]; !ok {
			return false
		}
	}
	return true
}

func compareFilterDependencies(a, b *FilterDependency) int {
	return strings.Compare(a.CodeId, b.CodeId)
}

// filterDependencies holds, for each asset filter by code ID, the code IDs of
// the filters it depends on. An empty set means the filter is unconditional.
type filterDependencies map[string]map[string]struct{}

// among returns the dependencies between the given filters, sorted by code
// ID. An unconditional filter has no entry. A filter that depends on a filter
// outside of the given ones has no entry either: a client could never match
// that dependency.
func (d filterDependencies) among(filters map[string]struct{}) []*FilterDependency {
	res := []*FilterDependency{}
	for codeID := range filters {
		dependsOn := d[codeID]
		if len(dependsOn) == 0 || !allIn(dependsOn, filters) {
			continue
		}
		res = append(res, &FilterDependency{
			CodeId:    codeID,
			DependsOn: slices.Sorted(maps.Keys(dependsOn)),
		})
	}
	slices.SortFunc(res, compareFilterDependencies)
	return res
}

// addPolicy adds the local asset filters of a policy, the same ones as
// gatherLocalAssetFilters, and records which of them are dependent.
//
// The computed filters of an open policy are all unconditional (see
// openPolicies). They include the filters of the policies it depends on.
func (d filterDependencies) addPolicy(ctx context.Context, policy *Policy, lookupQuery queryLookup, open *openPolicies) error {
	for _, group := range policy.Groups {
		if err := d.addGroup(ctx, group, lookupQuery); err != nil {
			return err
		}
	}
	for _, rf := range policy.RiskFactors {
		d.addRiskFactor(rf)
	}

	isOpen, err := open.isOpen(ctx, policy)
	if err != nil {
		return err
	}
	if isOpen {
		d.addUnconditional(policy.ComputedFilters)
	}
	return nil
}

// addGroup adds the filters of a group as unconditional, and the filters of
// its checks and queries as dependent on them.
func (d filterDependencies) addGroup(ctx context.Context, group *PolicyGroup, lookupQuery queryLookup) error {
	d.addUnconditional(group.Filters)

	queryFilters := &Filters{Items: map[string]*Mquery{}}
	for _, query := range slices.Concat(group.Checks, group.Queries) {
		merged, err := mergeBundleQuery(ctx, query, lookupQuery)
		if err != nil {
			return err
		}
		if err := queryFilters.AddQueryFiltersFn(ctx, merged, lookupQuery); err != nil {
			return err
		}
	}
	d.addDependent(queryFilters, group.Filters)
	return nil
}

// mergeBundleQuery returns the check or query of a group, merged with the
// query of the bundle it refers to: a group can override parts of that query.
// Without a query in the bundle, the group defines the query itself.
func mergeBundleQuery(ctx context.Context, query *Mquery, lookupQuery queryLookup) (*Mquery, error) {
	base, err := lookupQuery(ctx, query.Mrn)
	if err != nil && !errors.Is(err, ErrQueryNotFound) {
		return nil, err
	}
	if base == nil {
		return query, nil
	}
	return query.Merge(base), nil
}

// addRiskFactor adds every filter of a risk factor as unconditional.
func (d filterDependencies) addRiskFactor(rf *RiskFactor) {
	d.addUnconditional(rf.Filters)
	for _, query := range slices.Concat(rf.Checks, rf.Queries) {
		d.addUnconditional(query.Filters)
	}
}

// addUnconditional records the given filters (or nil) as filters that do not
// depend on any other filter, also when they were recorded as dependent before.
func (d filterDependencies) addUnconditional(filters *Filters) {
	for _, f := range filters.GetItems() {
		d[f.CodeId] = map[string]struct{}{}
	}
}

// addDependent records the given filters as filters that only matter when one
// of the group filters matches.
func (d filterDependencies) addDependent(filters *Filters, group *Filters) {
	if !canBeDependedOn(group) {
		d.addUnconditional(filters)
		return
	}
	for _, f := range filters.Items {
		d.addDependencies(f.CodeId, group)
	}
}

// canBeDependedOn reports if other filters can depend on the given group
// filters (or nil). There must be group filters, and each one needs a code ID,
// because a client finds the filters it depends on by code ID.
func canBeDependedOn(group *Filters) bool {
	for _, g := range group.GetItems() {
		if g.CodeId == "" {
			return false
		}
	}
	return len(group.GetItems()) != 0
}

// addDependencies records that a filter depends on the given group filters,
// in addition to the ones it depends on already. A filter that is
// unconditional somewhere else stays unconditional.
func (d filterDependencies) addDependencies(codeID string, group *Filters) {
	dependsOn, ok := d[codeID]
	if ok && len(dependsOn) == 0 {
		return
	}
	if !ok {
		dependsOn = map[string]struct{}{}
		d[codeID] = dependsOn
	}
	for _, g := range group.Items {
		dependsOn[g.CodeId] = struct{}{}
	}
}
