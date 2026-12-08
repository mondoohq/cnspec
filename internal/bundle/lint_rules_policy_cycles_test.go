// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"path/filepath"
	"testing"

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
