// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"fmt"
	"slices"
	"strings"
)

// A group of a policy can name other policies. A policy that reaches itself
// that way has no valid order to resolve in: a scan with such a bundle fails
// with an error that does not name the cause. The rule reports each policy of
// such a cycle, with the way back to it.
//
// It looks at the policies of one file. A cycle through a policy of another
// file is not seen.

func runRulePolicyCyclicDependency(ctx *LintContext, item any) []*Entry {
	p, ok := item.(*Policy)
	if !ok || ctx.PolicyBundle == nil {
		return nil
	}

	if ctx.policyCycles == nil {
		ctx.policyCycles = findPolicyCycles(ctx.PolicyBundle.Policies)
	}
	cycle := ctx.policyCycles.of(p)
	if cycle == nil {
		return nil
	}
	message := fmt.Sprintf("%s depends on itself through the policies of its groups", policyIdentifier(p))
	if len(cycle) > maxWayBackPolicies {
		message += fmt.Sprintf(", with %d other policies", len(cycle)-1)
	} else {
		message += ": " + strings.Join(newPolicyRefs(cycle).wayBack(p, p, map[*Policy]bool{p: true}), " -> ")
	}
	return []*Entry{{
		RuleID:  PolicyCyclicDependencyRuleID,
		Message: message,
		Level:   LevelError,
		Location: []Location{{
			File:   ctx.FilePath,
			Line:   p.FileContext.Line,
			Column: p.FileContext.Column,
		}},
	}}
}

// maxWayBackPolicies is the largest number of connected policies for which each
// of them is reported with the way back to it.
const maxWayBackPolicies = 100

// policyCycles are the policies of a file that reach themselves.
type policyCycles struct {
	refs policyRefs
	// connected maps each policy to the policies that it reaches and that reach
	// it, itself included.
	connected map[*Policy][]*Policy
}

// of returns the policies that are on cycles together with p, or nil when p is
// on none.
func (c *policyCycles) of(p *Policy) []*Policy {
	if len(c.connected[p]) > 1 || slices.Contains(c.refs.referencedBy(p), p) {
		return c.connected[p]
	}
	return nil
}

// findPolicyCycles looks at each policy and each reference once (Tarjan's
// strongly connected components).
func findPolicyCycles(policies []*Policy) *policyCycles {
	res := &policyCycles{refs: newPolicyRefs(policies), connected: map[*Policy][]*Policy{}}
	index := map[*Policy]int{} // in the order of the visits, from 1
	var stack []*Policy

	// visit returns the lowest index on the stack that p reaches.
	var visit func(p *Policy) int
	visit = func(p *Policy) int {
		index[p] = len(index) + 1
		low, start := index[p], len(stack)
		stack = append(stack, p)
		for _, next := range res.refs.referencedBy(p) {
			if index[next] == 0 {
				low = min(low, visit(next))
			} else if res.connected[next] == nil {
				low = min(low, index[next])
			}
		}
		if low == index[p] {
			component := slices.Clone(stack[start:])
			stack = stack[:start]
			for _, member := range component {
				res.connected[member] = component
			}
		}
		return low
	}
	for _, p := range policies {
		if index[p] == 0 {
			visit(p)
		}
	}
	return res
}

// policyRefs finds the policies of a file that a policy reference names.
type policyRefs struct {
	byUID map[string]*Policy
	byMRN map[string]*Policy
}

func newPolicyRefs(policies []*Policy) policyRefs {
	res := policyRefs{byUID: map[string]*Policy{}, byMRN: map[string]*Policy{}}
	for _, p := range policies {
		if p.Uid != "" {
			res.byUID[p.Uid] = p
		}
		if p.Mrn != "" {
			res.byMRN[p.Mrn] = p
		}
	}
	return res
}

// lookup returns the policy of the file that the reference names, or nil.
func (r policyRefs) lookup(ref *PolicyRef) *Policy {
	if p := r.byUID[ref.Uid]; p != nil {
		return p
	}
	return r.byMRN[ref.Mrn]
}

// referencedBy returns the policies of the file that the groups of the policy
// name.
func (r policyRefs) referencedBy(p *Policy) []*Policy {
	var res []*Policy
	for _, group := range p.Groups {
		for _, ref := range group.Policies {
			if referenced := r.lookup(ref); referenced != nil {
				res = append(res, referenced)
			}
		}
	}
	return res
}

// wayBack returns the policies on a way from cur back to start, with cur
// first and start last. It returns nil when there is no way back. seen has
// the policies that were looked at, so that another cycle on the way does not
// keep the walk going.
func (r policyRefs) wayBack(cur *Policy, start *Policy, seen map[*Policy]bool) []string {
	for _, next := range r.referencedBy(cur) {
		if next == start {
			return []string{policyRefName(cur), policyRefName(start)}
		}
		if seen[next] {
			continue
		}
		seen[next] = true
		if rest := r.wayBack(next, start, seen); rest != nil {
			return append([]string{policyRefName(cur)}, rest...)
		}
	}
	return nil
}

// policyRefName is the name of a policy in the way back: its UID, or its MRN
// when it has no UID.
func policyRefName(p *Policy) string {
	if p.Uid != "" {
		return p.Uid
	}
	return p.Mrn
}
