// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import "slices"

// filterRules says how the resolver decides if a policy applies to an asset.
type filterRules int

const (
	// filterRulesV1: a policy applies when one of its computed filters matched.
	// The computed filters of a policy are its own filters and those of the
	// policies it depends on. Content without filters adds nothing to them, so
	// it runs only when a filter of other content of the same policy matched.
	// An asset is refused when no filter matched.
	filterRulesV1 filterRules = iota
	// filterRulesV2: in addition, a policy applies to every asset when it has
	// content without filters. "No filters" means "every asset" at each level:
	// policy, group, check and query. An asset is refused when no check or
	// query applies to it.
	filterRulesV2
)

func filterRulesOf(policyFiltersV2 bool) filterRules {
	if policyFiltersV2 {
		return filterRulesV2
	}
	return filterRulesV1
}

// cacheKey returns the key of a resolved policy in the cache for the given
// checksum of the asset filters. The same filters can resolve to another
// policy with the V2 rules, so those have keys of their own.
func (r filterRules) cacheKey(filtersChecksum string) string {
	if r == filterRulesV2 {
		return checksumStrings(filtersChecksum, "policy-filters-v2")
	}
	return filtersChecksum
}

// policyApplies reports if the resolver looks at the content of the policy.
func (b *resolvedPolicyBuilder) policyApplies(policy *Policy) bool {
	if b.anyFilterMatches(policy.ComputedFilters) {
		return true
	}
	return b.rules == filterRulesV2 && b.hasContentWithoutFilters(policy)
}

// hasContentWithoutFilters reports if the policy has content that applies to
// every asset: content that addPolicy of the resolver adds without a matched
// filter.
func (b *resolvedPolicyBuilder) hasContentWithoutFilters(policy *Policy) bool {
	if known, ok := b.contentWithoutFilters[policy.Mrn]; ok {
		return known
	}

	res := slices.ContainsFunc(policy.Groups, b.groupHasContentWithoutFilters) ||
		slices.ContainsFunc(policy.RiskFactors, b.riskFactorNeedsNoFilters)
	b.contentWithoutFilters[policy.Mrn] = res
	return res
}

// groupHasContentWithoutFilters reports if the group has content for every
// asset: the group has no filters, and one of its checks or queries needs no
// filter, or one of its policies has content without filters.
//
// A group with filters needs one of them to match. That filter is a computed
// filter of the policy, so the policy applies without help. A group that is
// rejected or expired adds nothing (isGroupMatching).
func (b *resolvedPolicyBuilder) groupHasContentWithoutFilters(g *PolicyGroup) bool {
	if len(g.Filters.GetItems()) != 0 || !b.isGroupMatching(g) {
		return false
	}

	for _, ref := range slices.Concat(g.Checks, g.Queries) {
		if isOverride(ref.Action, g.Type) {
			continue
		}
		if query, ok := b.bundleMap.Queries[ref.Mrn]; ok && b.queryNeedsNoFilters(query) {
			return true
		}
	}

	for _, ref := range g.Policies {
		child := b.bundleMap.Policies[ref.Mrn]
		if child != nil && canRun(b.actionOverrides[child.Mrn]) && b.hasContentWithoutFilters(child) {
			return true
		}
	}
	return false
}

// queryNeedsNoFilters reports if addQuery adds the query without a matched
// filter. For a query with variants, addQuery takes the first variant that it
// can add and does not look at the filters of the query itself.
func (b *resolvedPolicyBuilder) queryNeedsNoFilters(query *Mquery) bool {
	if len(query.Variants) == 0 || !canRun(b.actionOverrides[query.Mrn]) {
		return hasNoFilters(query)
	}

	for _, ref := range query.Variants {
		if variant, ok := b.bundleMap.Queries[ref.Mrn]; ok && b.queryNeedsNoFilters(variant) {
			return true
		}
	}
	return false
}

// riskFactorNeedsNoFilters reports if addPolicy adds the risk factor without
// a matched filter: the risk factor has no filters, and one of its checks or
// queries has none either.
func (b *resolvedPolicyBuilder) riskFactorNeedsNoFilters(rf *RiskFactor) bool {
	if len(rf.Checks) == 0 || !canRun(b.actionOverrides[rf.Mrn]) || len(rf.Filters.GetItems()) != 0 {
		return false
	}
	return slices.ContainsFunc(slices.Concat(rf.Checks, rf.Queries), hasNoFilters)
}

func hasNoFilters(query *Mquery) bool {
	return len(query.Filters.GetItems()) == 0
}
