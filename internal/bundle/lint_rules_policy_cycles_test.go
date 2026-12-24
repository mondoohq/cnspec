// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The file has five policies:
//   - first-policy and second-policy name each other: both are reported.
//   - third-policy names itself: it is reported.
//   - entry-policy names first-policy. It leads into a cycle and is not in
//     one: it is not reported.
//   - leaf-policy names no policy: it is not reported.
func TestLintPolicyCyclicDependency(t *testing.T) {
	file, err := filepath.Abs("./testdata/fail-policy-cyclic-dependency.mql.yaml")
	require.NoError(t, err)

	results, err := Lint(schema, testLintOptions, file)
	require.NoError(t, err)

	assert.Equal(t, []*Entry{
		{
			RuleID:   PolicyCyclicDependencyRuleID,
			Level:    LevelError,
			Message:  "policy 'first-policy' depends on itself through the policies of its groups: first-policy -> second-policy -> first-policy",
			Location: []Location{{File: file, Line: 4, Column: 5}},
		},
		{
			RuleID:   PolicyCyclicDependencyRuleID,
			Level:    LevelError,
			Message:  "policy 'second-policy' depends on itself through the policies of its groups: second-policy -> first-policy -> second-policy",
			Location: []Location{{File: file, Line: 22, Column: 5}},
		},
		{
			RuleID:   PolicyCyclicDependencyRuleID,
			Level:    LevelError,
			Message:  "policy 'third-policy' depends on itself through the policies of its groups: third-policy -> third-policy",
			Location: []Location{{File: file, Line: 41, Column: 5}},
		},
	}, results.Entries)
}

func TestPolicyRefs_WayBack(t *testing.T) {
	t.Run("a way back through three policies", func(t *testing.T) {
		a := &Policy{Uid: "a", Groups: []*PolicyGroup{{Policies: []*PolicyRef{{Uid: "b"}}}}}
		b := &Policy{Uid: "b", Groups: []*PolicyGroup{{Policies: []*PolicyRef{{Uid: "c"}}}}}
		c := &Policy{Uid: "c", Groups: []*PolicyGroup{{Policies: []*PolicyRef{{Uid: "a"}}}}}
		refs := newPolicyRefs([]*Policy{a, b, c})

		assert.Equal(t, []string{"a", "b", "c", "a"}, refs.wayBack(a, a, map[*Policy]bool{a: true}))
	})

	t.Run("no way back from a policy that only leads into a cycle", func(t *testing.T) {
		entry := &Policy{Uid: "entry", Groups: []*PolicyGroup{{Policies: []*PolicyRef{{Uid: "a"}}}}}
		a := &Policy{Uid: "a", Groups: []*PolicyGroup{{Policies: []*PolicyRef{{Uid: "b"}}}}}
		b := &Policy{Uid: "b", Groups: []*PolicyGroup{{Policies: []*PolicyRef{{Uid: "a"}}}}}
		refs := newPolicyRefs([]*Policy{entry, a, b})

		assert.Nil(t, refs.wayBack(entry, entry, map[*Policy]bool{entry: true}))
	})

	t.Run("a reference to a policy that is not in the file ends the way", func(t *testing.T) {
		a := &Policy{Uid: "a", Groups: []*PolicyGroup{{Policies: []*PolicyRef{{Uid: "not-in-the-file"}}}}}
		refs := newPolicyRefs([]*Policy{a})

		assert.Nil(t, refs.wayBack(a, a, map[*Policy]bool{a: true}))
	})

	t.Run("a reference by MRN", func(t *testing.T) {
		a := &Policy{Mrn: "//test.sth/policies/a", Groups: []*PolicyGroup{{Policies: []*PolicyRef{{Mrn: "//test.sth/policies/b"}}}}}
		b := &Policy{Mrn: "//test.sth/policies/b", Groups: []*PolicyGroup{{Policies: []*PolicyRef{{Mrn: "//test.sth/policies/a"}}}}}
		refs := newPolicyRefs([]*Policy{a, b})

		assert.Equal(t, []string{"//test.sth/policies/a", "//test.sth/policies/b", "//test.sth/policies/a"}, refs.wayBack(a, a, map[*Policy]bool{a: true}))
	})
}

// The work grows with the number of policies: each policy of the file is
// checked, but the file is walked once.
func TestLintPolicyCyclicDependency_ManyPolicies(t *testing.T) {
	const n = 20000
	chain := func(prefix string, last string) []*Policy {
		res := make([]*Policy, n)
		for i := range res {
			next := prefix + strconv.Itoa(i+1)
			if i == n-1 {
				next = last
			}
			res[i] = &Policy{Uid: prefix + strconv.Itoa(i), Groups: []*PolicyGroup{{Policies: []*PolicyRef{{Uid: next}}}}}
		}
		return res
	}
	// Each policy of the chain also names itself, so each has a way back.
	selves := chain("self", "none")
	for _, p := range selves {
		p.Groups[0].Policies = append(p.Groups[0].Policies, &PolicyRef{Uid: p.Uid})
	}
	policies := slices.Concat(chain("chain", "none"), chain("ring", "ring0"), selves)

	ctx := &LintContext{PolicyBundle: &Bundle{Policies: policies}}
	var entries []*Entry
	start := time.Now()
	for _, p := range policies {
		p.FileContext = FileContext{Line: 1, Column: 1}
		entries = append(entries, runRulePolicyCyclicDependency(ctx, p)...)
	}
	assert.Less(t, time.Since(start), 5*time.Second)

	require.Len(t, entries, 2*n, "the ring and the policies that name themselves")
	assert.Equal(t, "policy 'ring0' depends on itself through the policies of its groups, with 19999 other policies", entries[0].Message)
	assert.Equal(t, "policy 'self0' depends on itself through the policies of its groups: self0 -> self0", entries[n].Message)
}
