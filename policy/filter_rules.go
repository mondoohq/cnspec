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

// keepIfSomethingApplies is the last step of addPolicy with the V2 rules. A
// policy applies when addPolicy connected a check, query, risk factor or
// policy to it. A policy to which nothing applies is taken out again.
func (b *resolvedPolicyBuilder) keepIfSomethingApplies(policy *Policy) bool {
	if len(b.reportsFromEdges[policy.Mrn]) != 0 {
		return true
	}
	delete(b.nodes, policy.Mrn)
	return false
}
