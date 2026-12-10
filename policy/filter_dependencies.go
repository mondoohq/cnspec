// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"maps"
	"slices"

	"github.com/rs/zerolog/log"
)

// An asset filter can depend on other asset filters: the filter of a check or
// query only matters when a filter of its group matches, because the resolver
// looks at a group's checks and queries only after the group itself matched.
//
// So the filters are a hierarchy. The dependencies that this file reports
// have two levels. A root is a group filter, or a filter with no group filter
// in front of it. A child is the filter of a check or query in a group with
// filters, and it depends on roots only: a filter that is a root anywhere is
// never a child.
//
// A filter can also depend on another filter of its own block, which it
// names by uid in depends_on (see Filters.dependency). Then it depends only on
// that filter, and that filter takes the place of the filter in the
// hierarchy above:
//
//	filters:
//	  - uid: is-terraform-hcl
//	    mql: asset.platform == "terraform-hcl"
//	  - mql: terraform.resources.contains(nameLabel == "google_kms_crypto_key")
//	    depends_on: is-terraform-hcl
//
// A client does not rely on the two levels. It runs the filters level by
// level to any depth (executor.ExecuteFilterQueriesWithDependencies), so a
// service can report deeper dependencies, for example for the group filters
// of a policy that is nested in a group with filters.
//
// GetPolicyFiltersV2 reports these dependencies next to the filters. A client
// evaluates a dependent filter only when one of the filters it depends on
// matched (see executor.ExecuteFilterQueriesWithDependencies). Its matched
// filters are resolved with the V2 filter rules (see filter_rules.go): a
// filter that was skipped must not decide if the resolver looks at a policy.
//
// The list of dependencies is best effort. A filter that is evaluated without
// need costs time and changes nothing: the resolver ignores it. A filter that
// is listed as dependent by mistake hides a policy from the asset. So whenever
// a dependency cannot be determined reliably here, the filter is
// unconditional.

// AssetFilterDependencies returns the dependencies between the given asset
// filters of a policy in this bundle: each filter that is only used as the
// filter of checks and queries inside groups with filters, with the code IDs
// of those group filters. It looks at every policy in the bundle, so the
// bundle must hold the policy and all policies it depends on.
//
// A filter without an entry is unconditional. When a variant of a query
// cannot be looked up, the uses of its filters are not all known, so no
// dependencies are returned at all.
func (b *Bundle) AssetFilterDependencies(filters []*Mquery) []*FilterDependency {
	deps := &filterDependencies{queries: b.ToMap().Queries, dependsOn: map[string][]string{}}
	for _, p := range b.Policies {
		if err := deps.addPolicy(p); err != nil {
			log.Debug().Err(err).Str("policy", p.Mrn).
				Msg("cannot determine the dependencies between asset filters, every filter is unconditional")
			return nil
		}
	}
	return deps.among(filters)
}

// filterDependencies collects how the asset filters of a bundle are used.
type filterDependencies struct {
	// queries are the queries of the bundle by MRN.
	queries map[string]*Mquery
	// dependsOn has, for the code ID of each asset filter, the code IDs of the
	// group filters it depends on. An empty list means that the filter is
	// unconditional: it is used without a group filter in front of it.
	dependsOn map[string][]string
}

// addPolicy adds the asset filters of the groups and risk factors of a
// policy. For the groups it reads them as gatherLocalAssetFilters does.
func (d *filterDependencies) addPolicy(policy *Policy) error {
	for _, group := range policy.Groups {
		if err := d.addGroup(group); err != nil {
			return err
		}
	}
	for _, rf := range policy.RiskFactors {
		d.addRiskFactor(rf)
	}
	return nil
}

// addGroup adds the filters of a group as unconditional, and the filters of
// its checks and queries as dependent on them.
func (d *filterDependencies) addGroup(group *PolicyGroup) error {
	d.addUnconditional(group.Filters)

	for _, query := range slices.Concat(group.Checks, group.Queries) {
		blocks, err := d.filterBlocks(d.withBundleQuery(query))
		if err != nil {
			return err
		}
		for _, block := range blocks {
			d.addDependent(block, group.Filters)
		}
	}
	return nil
}

// filterBlocks returns the filters block of a query and the ones of its
// variants, as AddQueryFilters reads them. A depends_on names a filter of the
// same block, so the blocks stay apart here.
func (d *filterDependencies) filterBlocks(query *Mquery) ([]*Filters, error) {
	var blocks []*Filters
	if query.Filters != nil {
		blocks = append(blocks, query.Filters)
	}
	for _, ref := range query.Variants {
		variant, ok := d.queries[ref.Mrn]
		if !ok {
			return nil, ErrQueryNotFound
		}
		variantBlocks, err := d.filterBlocks(variant)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, variantBlocks...)
	}
	return blocks, nil
}

// withBundleQuery returns the check or query of a group, merged with the
// query of the bundle it refers to: a group can override parts of that query.
// Without a query in the bundle, the group defines the query itself.
func (d *filterDependencies) withBundleQuery(query *Mquery) *Mquery {
	base := d.queries[query.Mrn]
	if base == nil {
		return query
	}
	return query.Merge(base)
}

// addRiskFactor adds every filter of a risk factor as unconditional.
func (d *filterDependencies) addRiskFactor(rf *RiskFactor) {
	d.addUnconditional(rf.Filters)
	for _, query := range slices.Concat(rf.Checks, rf.Queries) {
		d.addUnconditional(query.Filters)
	}
}

// addUnconditional records the given filters (or nil) as unconditional, also
// when they were recorded as dependent before. A filter that depends on
// another filter of the block depends on that filter only.
func (d *filterDependencies) addUnconditional(filters *Filters) {
	for _, f := range filters.GetItems() {
		if dependency := filters.dependency(f); dependency != nil {
			d.addLink(f.CodeId, dependency.CodeId)
			continue
		}
		d.dependsOn[f.CodeId] = []string{}
	}
}

// addLink records that a filter depends on another filter of its block. A
// filter that is unconditional somewhere else stays unconditional.
func (d *filterDependencies) addLink(codeID string, dependsOn string) {
	if d.isUnconditional(codeID) {
		return
	}
	d.addDependency(codeID, dependsOn)
}

// isUnconditional reports if the filter was recorded as unconditional.
func (d *filterDependencies) isUnconditional(codeID string) bool {
	dependsOn, recorded := d.dependsOn[codeID]
	return recorded && len(dependsOn) == 0
}

// addDependent records that the given filters depend on the group filters. A
// filter that is unconditional somewhere else stays unconditional. In a group
// without filters, the filters are unconditional.
func (d *filterDependencies) addDependent(filters *Filters, groupFilters *Filters) {
	if len(groupFilters.GetItems()) == 0 {
		d.addUnconditional(filters)
		return
	}
	for _, f := range filters.Items {
		if d.isUnconditional(f.CodeId) {
			continue
		}
		if dependency := filters.dependency(f); dependency != nil {
			d.addLink(f.CodeId, dependency.CodeId)
			continue
		}
		for _, g := range groupFilters.Items {
			d.addDependency(f.CodeId, g.CodeId)
		}
	}
}

func (d *filterDependencies) addDependency(codeID string, dependsOn string) {
	if !slices.Contains(d.dependsOn[codeID], dependsOn) {
		d.dependsOn[codeID] = append(d.dependsOn[codeID], dependsOn)
	}
}

// among returns the dependencies between the given filters, sorted by code
// ID. An unconditional filter has no entry. A filter that depends on a filter
// outside of the given ones has no entry either: a client could never match
// that dependency. This is also the case for a group filter without a code
// ID.
func (d *filterDependencies) among(filters []*Mquery) []*FilterDependency {
	given := codeIDs(filters)

	res := []*FilterDependency{}
	for _, codeID := range slices.Sorted(maps.Keys(given)) {
		dependsOn := d.dependsOn[codeID]
		if len(dependsOn) == 0 || !hasAll(given, dependsOn) {
			continue
		}
		res = append(res, &FilterDependency{CodeId: codeID, DependsOn: slices.Sorted(slices.Values(dependsOn))})
	}
	return res
}

// codeIDs returns the code IDs of the given filters as a set.
func codeIDs(filters []*Mquery) map[string]bool {
	res := make(map[string]bool, len(filters))
	for _, f := range filters {
		res[f.CodeId] = true
	}
	return res
}

func hasAll(codeIDs map[string]bool, wanted []string) bool {
	for _, w := range wanted {
		if !codeIDs[w] {
			return false
		}
	}
	return true
}
