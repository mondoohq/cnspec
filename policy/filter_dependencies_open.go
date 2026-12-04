// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"
	"slices"
)

// The resolver uses the filters of a policy for one more decision: it looks
// at a policy only when one of the policy's computed filters matched. A
// dependent filter can make that decision on its own, also when its group did
// not match.
//
// This has an effect when the policy has content that needs no matched filter
// of its own: a check without filters in a group without filters, for
// example. Such a check runs as soon as the resolver looks at the policy. A
// policy with content like that is open, and every one of its computed filters
// is unconditional.

// openPolicies finds the open policies of a bundle.
type openPolicies struct {
	policies    map[string]*Policy
	lookupQuery queryLookup
	// known holds the answer for each policy that was looked at.
	known map[string]bool
}

func newOpenPolicies(policies []*Policy, lookupQuery queryLookup) *openPolicies {
	res := &openPolicies{
		policies:    make(map[string]*Policy, len(policies)),
		lookupQuery: lookupQuery,
		known:       map[string]bool{},
	}
	for _, p := range policies {
		res.policies[p.Mrn] = p
	}
	return res
}

// isOpen reports if the policy has content that the resolver adds without a
// matched filter, once it looks at the policy.
func (o *openPolicies) isOpen(ctx context.Context, policy *Policy) (bool, error) {
	if open, ok := o.known[policy.Mrn]; ok {
		return open, nil
	}
	// A policy that is reached again from one of its own groups adds nothing.
	o.known[policy.Mrn] = false

	open, err := o.hasContentWithoutFilter(ctx, policy)
	if err != nil {
		return false, err
	}
	o.known[policy.Mrn] = open
	return open, nil
}

func (o *openPolicies) hasContentWithoutFilter(ctx context.Context, policy *Policy) (bool, error) {
	for _, group := range policy.Groups {
		if len(group.Filters.GetItems()) != 0 {
			continue
		}
		open, err := o.groupHasContentWithoutFilter(ctx, group)
		if err != nil || open {
			return open, err
		}
	}
	return slices.ContainsFunc(policy.RiskFactors, riskFactorNeedsNoFilter), nil
}

// groupHasContentWithoutFilter looks at a group without filters. Its content
// needs no matched filter when it has a check or query that runs without one,
// or an open policy that has no computed filters at all.
func (o *openPolicies) groupHasContentWithoutFilter(ctx context.Context, group *PolicyGroup) (bool, error) {
	for _, query := range slices.Concat(group.Checks, group.Queries) {
		merged, err := mergeBundleQuery(ctx, query, o.lookupQuery)
		if err != nil {
			return false, err
		}
		open, err := o.queryNeedsNoFilter(ctx, merged)
		if err != nil || open {
			return open, err
		}
	}

	for _, ref := range group.Policies {
		child, ok := o.policies[ref.Mrn]
		if !ok || len(child.ComputedFilters.GetItems()) != 0 {
			continue
		}
		open, err := o.isOpen(ctx, child)
		if err != nil || open {
			return open, err
		}
	}
	return false, nil
}

// queryNeedsNoFilter reports if the resolver adds the query without a matched
// filter. For a query with variants the resolver takes the first variant that
// it can add, and does not look at the filters of the query itself.
func (o *openPolicies) queryNeedsNoFilter(ctx context.Context, query *Mquery) (bool, error) {
	if len(query.Variants) == 0 {
		return len(query.Filters.GetItems()) == 0, nil
	}

	for _, ref := range query.Variants {
		variant, err := o.lookupQuery(ctx, ref.Mrn)
		if err != nil {
			return false, err
		}
		open, err := o.queryNeedsNoFilter(ctx, variant)
		if err != nil || open {
			return open, err
		}
	}
	return false, nil
}

// riskFactorNeedsNoFilter reports if the resolver adds the risk factor without
// a matched filter: the risk factor has no filters, and one of its checks or
// queries has none either.
func riskFactorNeedsNoFilter(rf *RiskFactor) bool {
	if len(rf.Filters.GetItems()) != 0 {
		return false
	}
	return slices.ContainsFunc(slices.Concat(rf.Checks, rf.Queries), func(q *Mquery) bool {
		return len(q.Filters.GetItems()) == 0
	})
}
