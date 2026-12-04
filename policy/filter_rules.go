// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import "slices"

// The resolver has two sets of rules to decide if a policy applies to an
// asset. A resolve request chooses the V2 rules with policy_filters_v2.
//
// V1 rules: a policy applies when one of its computed filters matched. The
// computed filters of a policy are its own filters and those of the policies
// it depends on. A check without filters adds nothing to them, so it runs
// only when a filter of other content of the same policy matched. A filter
// that has no effect of its own, such as the filter of a check in a group
// that did not match, makes its policy apply. An asset is refused when no
// filter matched.
//
// V2 rules: a policy applies when something in it applies. A group applies
// when it has no filters or one of them matched. A check or query applies
// when it has no filters or one of them matched. "No filters" means "every
// asset" at each level. The computed filters are not used. An asset is
// refused when the resolved policy has no query to execute.

// policyApplies reports if the resolver looks at the content of the policy.
func (b *resolvedPolicyBuilder) policyApplies(policy *Policy) bool {
	if !b.policyFiltersV2 {
		return b.anyFilterMatches(policy.ComputedFilters)
	}
	return b.hasApplicableContent(policy)
}

// hasApplicableContent reports if something in the policy applies to the
// asset. It follows the steps of addPolicy.
func (b *resolvedPolicyBuilder) hasApplicableContent(policy *Policy) bool {
	return slices.ContainsFunc(policy.Groups, b.groupHasApplicableContent) ||
		slices.ContainsFunc(policy.RiskFactors, b.riskFactorApplies)
}

// groupHasApplicableContent reports if the group applies to the asset and one
// of its checks, queries or policies applies too.
//
// An entry that only overrides a check counts when that check applies:
// addPolicy takes the properties of the entry.
func (b *resolvedPolicyBuilder) groupHasApplicableContent(g *PolicyGroup) bool {
	if !b.isGroupMatching(g) {
		return false
	}

	for _, ref := range slices.Concat(g.Checks, g.Queries) {
		if query, ok := b.bundleMap.Queries[ref.Mrn]; ok && b.queryApplies(query) {
			return true
		}
	}

	for _, ref := range g.Policies {
		child := b.bundleMap.Policies[ref.Mrn]
		if child != nil && canRun(b.actionOverrides[child.Mrn]) && b.hasApplicableContent(child) {
			return true
		}
	}
	return false
}

// queryApplies reports if addQuery adds the query. For a query with variants,
// addQuery takes the first variant that it can add and does not look at the
// filters of the query itself.
func (b *resolvedPolicyBuilder) queryApplies(query *Mquery) bool {
	if len(query.Variants) == 0 || !canRun(b.actionOverrides[query.Mrn]) {
		return b.anyFilterMatches(query.Filters)
	}

	for _, ref := range query.Variants {
		if variant, ok := b.bundleMap.Queries[ref.Mrn]; ok && b.queryApplies(variant) {
			return true
		}
	}
	return false
}

// riskFactorApplies reports if addPolicy adds the risk factor: its filters
// apply, and one of its checks or queries applies.
func (b *resolvedPolicyBuilder) riskFactorApplies(rf *RiskFactor) bool {
	if len(rf.Checks) == 0 || !canRun(b.actionOverrides[rf.Mrn]) || !b.anyFilterMatches(rf.Filters) {
		return false
	}
	return slices.ContainsFunc(slices.Concat(rf.Checks, rf.Queries), b.filtersApply)
}

// filtersApply reports if the query has no filters or one of them matched.
func (b *resolvedPolicyBuilder) filtersApply(query *Mquery) bool {
	return b.anyFilterMatches(query.Filters)
}
