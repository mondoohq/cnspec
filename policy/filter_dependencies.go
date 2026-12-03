// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"
	"errors"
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
// bundle must hold the policy and all policies it depends on.
//
// A filter without an entry is unconditional. When a query of the bundle
// cannot be looked up, the uses of its filters are not all known, so no
// dependencies are returned at all.
func (b *Bundle) AssetFilterDependencies(ctx context.Context, computed *Filters) []*FilterDependency {
	queries := make(bundleQueries, len(b.Queries))
	for _, q := range b.Queries {
		queries[q.Mrn] = q
	}

	all := filterDependencies{}
	for _, p := range b.Policies {
		if err := all.addPolicy(ctx, p, queries.lookup); err != nil {
			log.Warn().Err(err).Str("policy", p.Mrn).
				Msg("cannot determine the dependencies between asset filters, every filter is unconditional")
			return nil
		}
	}

	served := make(map[string]struct{}, len(computed.GetItems()))
	for _, f := range computed.GetItems() {
		served[f.CodeId] = struct{}{}
	}

	res := []*FilterDependency{}
	for codeID := range served {
		dependsOn := all[codeID]
		if len(dependsOn) == 0 || !allIn(dependsOn, served) {
			continue
		}

		dep := &FilterDependency{CodeId: codeID}
		for d := range dependsOn {
			dep.DependsOn = append(dep.DependsOn, d)
		}
		slices.Sort(dep.DependsOn)
		res = append(res, dep)
	}
	slices.SortFunc(res, compareFilterDependencies)
	return res
}

func compareFilterDependencies(a, b *FilterDependency) int {
	return strings.Compare(a.CodeId, b.CodeId)
}

// bundleQueries are the queries of a bundle by MRN.
type bundleQueries map[string]*Mquery

func (q bundleQueries) lookup(_ context.Context, mrn string) (*Mquery, error) {
	query, ok := q[mrn]
	if !ok {
		return nil, ErrQueryNotFound
	}
	return query, nil
}

func allIn(codeIDs map[string]struct{}, other map[string]struct{}) bool {
	for k := range codeIDs {
		if _, ok := other[k]; !ok {
			return false
		}
	}
	return true
}

// filterDependencies holds, for each asset filter by code ID, the code IDs of
// the filters it depends on. An empty set means the filter is unconditional.
type filterDependencies map[string]map[string]struct{}

// addPolicy adds the local asset filters of a policy, the same ones as
// gatherLocalAssetFilters, and records which of them are dependent.
func (d filterDependencies) addPolicy(ctx context.Context, policy *Policy, lookupQuery func(ctx context.Context, mrn string) (*Mquery, error)) error {
	for _, group := range policy.Groups {
		d.addUnconditional(group.Filters)

		groupQueryFilters := &Filters{Items: map[string]*Mquery{}}
		for _, check := range group.Checks {
			base, err := lookupQuery(ctx, check.Mrn)
			if err != nil && !errors.Is(err, ErrQueryNotFound) {
				return err
			}
			if base != nil {
				// The group refers to a query of the bundle and can override
				// parts of it. Without one, it defines the check itself.
				check = check.Merge(base)
			}
			if err := groupQueryFilters.AddQueryFiltersFn(ctx, check, lookupQuery); err != nil {
				return err
			}
		}
		for _, query := range group.Queries {
			base, err := lookupQuery(ctx, query.Mrn)
			if err != nil && !errors.Is(err, ErrQueryNotFound) {
				return err
			}
			if base != nil {
				// The group refers to a query of the bundle and can override
				// parts of it. Without one, it defines the query itself.
				query = query.Merge(base)
			}
			if err := groupQueryFilters.AddQueryFiltersFn(ctx, query, lookupQuery); err != nil {
				return err
			}
		}
		d.addDependent(groupQueryFilters, group.Filters)
	}

	for _, rf := range policy.RiskFactors {
		d.addUnconditional(rf.Filters)
		for _, check := range rf.Checks {
			d.addUnconditional(check.Filters)
		}
		for _, query := range rf.Queries {
			d.addUnconditional(query.Filters)
		}
	}
	return nil
}

// addUnconditional records the given filters (or nil) as filters that do not
// depend on any other filter, also when they were recorded as dependent before.
func (d filterDependencies) addUnconditional(filters *Filters) {
	for _, f := range filters.GetItems() {
		d[f.CodeId] = map[string]struct{}{}
	}
}

// addDependent records the given filters as filters that only matter when one
// of the group filters matches. Without group filters they are unconditional.
func (d filterDependencies) addDependent(filters *Filters, group *Filters) {
	if len(group.GetItems()) == 0 {
		d.addUnconditional(filters)
		return
	}
	for _, g := range group.Items {
		if g.CodeId == "" {
			// A client finds the filters it depends on by code ID. Without
			// one, the dependency cannot be expressed.
			d.addUnconditional(filters)
			return
		}
	}

	for _, f := range filters.Items {
		dependsOn, ok := d[f.CodeId]
		if ok && len(dependsOn) == 0 {
			// Already unconditional somewhere else.
			continue
		}
		if !ok {
			dependsOn = map[string]struct{}{}
			d[f.CodeId] = dependsOn
		}
		for _, g := range group.Items {
			dependsOn[g.CodeId] = struct{}{}
		}
	}
}
