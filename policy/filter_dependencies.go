// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"
	"maps"

	"google.golang.org/protobuf/proto"
)

// An asset filter can depend on other asset filters: the filter of a check or
// query only matters when a filter of its group matches, because the resolver
// looks at a group's checks and queries only after the group itself matched.
//
// The dependency is stored in the filter's own Filters field, as the code IDs
// of the group's filters. A filter with no entries there is unconditional.
//
// A client evaluates a dependent filter only when one of the filters it depends
// on matched (see executor.ExecuteFilterQueries). A client that does not know
// about dependencies evaluates every filter, and the resolver gives the same
// result.

// AssetFiltersWithDependencies returns the given computed asset filters of a
// policy in this bundle. A filter that is only used as the filter of checks
// and queries inside groups with filters carries those group filters as its
// dependencies. It looks at every policy in the bundle, so the bundle must
// hold the policy and all policies it depends on.
//
// The given filters are not changed. A dependent filter is a copy.
func (b *Bundle) AssetFiltersWithDependencies(ctx context.Context, computed *Filters) ([]*Mquery, error) {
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

	all := &Filters{Items: map[string]*Mquery{}}
	for _, p := range b.Policies {
		if err := all.addPolicyFilterDependencies(ctx, p, lookupQuery); err != nil {
			return nil, err
		}
	}

	res := make([]*Mquery, 0, len(computed.GetItems()))
	for _, f := range computed.GetItems() {
		dependsOn := all.Items[f.CodeId].GetFilters()
		if len(dependsOn.GetItems()) == 0 || !dependsOn.allIn(computed) {
			res = append(res, f)
			continue
		}

		dependent := proto.Clone(f).(*Mquery)
		dependent.Filters = dependsOn
		res = append(res, dependent)
	}
	return res, nil
}

// allIn says if every one of these filters is also in the other filters.
func (s *Filters) allIn(other *Filters) bool {
	for k := range s.Items {
		if _, ok := other.Items[k]; !ok {
			return false
		}
	}
	return true
}

// addPolicyFilterDependencies adds the local asset filters of a policy, like
// gatherLocalAssetFilters, and records which of them are dependent.
func (s *Filters) addPolicyFilterDependencies(ctx context.Context, policy *Policy, lookupQuery func(ctx context.Context, mrn string) (*Mquery, error)) error {
	for _, group := range policy.Groups {
		s.addUnconditional(group.Filters)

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
		s.addDependent(groupQueryFilters, group.Filters)
	}

	for _, rf := range policy.RiskFactors {
		s.addUnconditional(rf.Filters)
		for _, check := range rf.Checks {
			s.addUnconditional(check.Filters)
		}
		for _, query := range rf.Queries {
			s.addUnconditional(query.Filters)
		}
	}
	return nil
}

// addUnconditional adds the given filters (or nil) as filters that do not
// depend on any other filter, also when they were added as dependent before.
func (s *Filters) addUnconditional(child *Filters) {
	for _, f := range child.GetItems() {
		s.Items[f.CodeId] = &Mquery{CodeId: f.CodeId}
	}
}

// addDependent adds the given filters as filters that only matter when one of
// the group filters matches. Without group filters they are unconditional.
func (s *Filters) addDependent(child *Filters, group *Filters) {
	if len(group.GetItems()) == 0 {
		s.addUnconditional(child)
		return
	}

	dependsOn := make(map[string]*Mquery, len(group.Items))
	for _, f := range group.Items {
		if f.CodeId == "" {
			// A client finds the filters it depends on by code ID. Without
			// one, the dependency cannot be expressed.
			s.addUnconditional(child)
			return
		}
		dependsOn[f.CodeId] = &Mquery{CodeId: f.CodeId}
	}

	for _, f := range child.Items {
		existing, ok := s.Items[f.CodeId]
		if !ok {
			s.Items[f.CodeId] = &Mquery{CodeId: f.CodeId, Filters: &Filters{Items: maps.Clone(dependsOn)}}
			continue
		}
		if len(existing.Filters.GetItems()) == 0 {
			// Already unconditional somewhere else.
			continue
		}
		maps.Copy(existing.Filters.Items, dependsOn)
	}
}
