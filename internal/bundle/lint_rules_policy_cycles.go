// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"fmt"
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

	wayBack := newPolicyRefs(ctx.PolicyBundle.Policies).wayBack(p, p, map[*Policy]bool{p: true})
	if wayBack == nil {
		return nil
	}
	return []*Entry{{
		RuleID:  PolicyCyclicDependencyRuleID,
		Message: fmt.Sprintf("%s depends on itself through the policies of its groups: %s", policyIdentifier(p), strings.Join(wayBack, " -> ")),
		Level:   LevelError,
		Location: []Location{{
			File:   ctx.FilePath,
			Line:   p.FileContext.Line,
			Column: p.FileContext.Column,
		}},
	}}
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
