// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"
	"sort"
)

// An asset filter can depend on other asset filters: the filter of a check or
// query only matters when a filter of its group matches, because the resolver
// looks at a group's checks and queries only after the group itself matched.
//
// GetPolicyFilters reports these dependencies next to the filters
// (Mqueries.Dependencies). A client evaluates a dependent filter only when one
// of the filters it depends on matched (see executor.ExecuteFilterQueries). A
// client that does not know about dependencies evaluates every filter, and
// the resolver gives the same result.

// AssetFilterDependencies returns the dependencies between the given computed
// asset filters of a policy in this bundle: each filter that is only used as
// the filter of checks and queries inside groups with filters, with the code
// IDs of those group filters. It looks at every policy in the bundle, so the
// bundle must hold the policy and all policies it depends on.
//
// A filter without an entry is unconditional.
func (b *Bundle) AssetFilterDependencies(ctx context.Context, computed *Filters) ([]*FilterDependency, error) {
	queries := make(map[string]*Mquery, len(b.Queries))
	for _, q := range b.Queries {
		queries[q.Mrn] = q
	}
	lookupQuery := func(_ context.Context, mrn string) (*Mquery, error) {
		q, ok := queries[mrn]
		if !ok {
			return nil, ErrQueryNotFound
		}
		return q, nil
	}

	all := filterDependencies{}
	for _, p := range b.Policies {
		if err := all.addPolicy(ctx, p, lookupQuery); err != nil {
			return nil, err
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
		sort.Strings(dep.DependsOn)
		res = append(res, dep)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].CodeId < res[j].CodeId })
	return res, nil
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
			if base, _ := lookupQuery(ctx, check.Mrn); base != nil { //nolint: errcheck
				check = check.Merge(base)
			}
			if err := groupQueryFilters.AddQueryFiltersFn(ctx, check, lookupQuery); err != nil {
				return err
			}
		}
		for _, query := range group.Queries {
			if base, _ := lookupQuery(ctx, query.Mrn); base != nil { //nolint: errcheck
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
