// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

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
// level. A policy applies when something in it applies. An asset is refused
// when nothing applies to it.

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
func (b *resolvedPolicyBuilder) keepIfSomethingApplies(policy *Policy, propsBefore PropsCache) bool {
	if len(b.reportsFromEdges[policy.Mrn]) != 0 {
		return true
	}
	delete(b.nodes, policy.Mrn)
	b.propsCache = propsBefore
	return false
}

// filtersOfRefusal returns the asset filters for the error of an asset to
// which no policy applies. With the V1 rules that asset matched no filter, or
// only filters the policies do not have. With the V2 rules it can have a
// matched filter and still nothing that applies, so the error is the one of
// an asset without a matched filter: the two cases are one for a client.
func (b *resolvedPolicyBuilder) filtersOfRefusal(assetFilters []*Mquery) []*Mquery {
	if b.policyFiltersV2 {
		return nil
	}
	return assetFilters
}
