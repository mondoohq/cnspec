// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import "slices"

// The resolver has two sets of rules to decide if a policy applies to an
// asset. It uses the V2 rules when the mql feature PolicyFiltersV2 is active
// in the context of the resolve call. A scan has the feature in its context.
// A service sets it for the scope it switched the feature on for.
//
// V1 rules: addPolicy looks at a policy when one of its computed filters
// matched. The computed filters of a policy are its own filters and those of
// the policies it depends on. A check without filters adds nothing to them,
// so it runs only when a filter of other content of the same policy matched.
// A filter that has no effect of its own, such as the filter of a check in a
// group that did not match, makes its policy apply. An asset is refused when
// no filter matched.
//
// V2 rules: addPolicy looks at every policy and does not use the computed
// filters. A group applies when it has no filters or one of them matched,
// and so does a check or query: "no filters" means "every asset" at each
// level. A policy applies when something in it applies. An asset to which
// nothing applies is handled as with the V1 rules: refused when no filter
// matched, and a policy without checks when one did.

// matchingFiltersOrRefusal returns the filters of the policy that matched on
// the asset, or the refusal of the asset.
//
//	V1 rules: no filter matched -> refused. Every check needs a matched filter.
//	V2 rules: no filter matched -> not refused here. A check without filters
//	          can still apply, so the build decides (keepIfSomethingApplies).
func matchingFiltersOrRefusal(policyMrn string, assetFilters []*Mquery, policy *Policy, policyFiltersV2 bool) ([]*Mquery, error) {
	matching, err := MatchingAssetFilters(policyMrn, assetFilters, policy)
	if err != nil {
		return nil, err
	}
	if len(matching) == 0 && !policyFiltersV2 {
		return matching, NewAssetMatchError(policyMrn, "policies", "no-matching-policy", assetFilters, policy.ComputedFilters)
	}
	return matching, nil
}

// propsBeforePolicy returns the properties as they are before addPolicy looks
// at a policy with the V2 rules. addPolicy takes the properties of a policy
// first, and with the V2 rules it does not know yet if the policy applies.
// Without the V2 rules there is nothing to take back.
func (b *resolvedPolicyBuilder) propsBeforePolicy() PropsCache {
	if !b.policyFiltersV2 {
		return PropsCache{}
	}
	return b.propsCache.clone()
}

// keepIfSomethingApplies is the last step of addPolicy with the V2 rules. A
// policy applies when addPolicy connected a check, query, risk factor or
// policy to it. A policy to which nothing applies is taken out again, with
// the properties that addPolicy took from it: a property of a policy that
// does not apply must not change a check of a policy that does.
//
// A policy with an override in a group that applies stays, as with the V1
// rules. An override connects nothing to its policy: it changes a check that
// another policy has, and the properties of its policy belong to it.
//
// The root policy stays when a filter of the asset matched, as with the V1
// rules: such an asset gets a policy without checks. An asset with no matched
// filter and nothing that applies is refused, also as with the V1 rules.
func (b *resolvedPolicyBuilder) keepIfSomethingApplies(policy *Policy, propsBefore PropsCache) bool {
	if len(b.reportsFromEdges[policy.Mrn]) != 0 {
		return true
	}
	if policy.Mrn == b.bundleMrn && len(b.assetFilters) != 0 {
		return true
	}
	if b.hasOverrideThatApplies(policy) {
		return true
	}
	delete(b.nodes, policy.Mrn)
	b.propsCache = propsBefore
	return false
}

// hasOverrideThatApplies reports if a group of the policy applies and has an
// override for a check or query.
func (b *resolvedPolicyBuilder) hasOverrideThatApplies(policy *Policy) bool {
	for _, g := range policy.Groups {
		if b.isGroupMatching(g) && hasOverride(g) {
			return true
		}
	}
	return false
}

// hasOverride reports if an entry of the group is an override.
func hasOverride(group *PolicyGroup) bool {
	for _, q := range slices.Concat(group.Checks, group.Queries) {
		if isOverride(q.Action, group.Type) {
			return true
		}
	}
	return false
}
