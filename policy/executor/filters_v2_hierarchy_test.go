// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package executor

import (
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy"
)

// filtersResp builds a GetPolicyFiltersV2 response from code IDs: the filters
// in the given order, and for each child the roots it is under.
func filtersResp(filters []string, rootsOf map[string][]string) *policy.GetPolicyFiltersV2Resp {
	res := &policy.GetPolicyFiltersV2Resp{}
	for _, codeID := range filters {
		res.Filters = append(res.Filters, &policy.Mquery{CodeId: codeID})
	}
	for codeID, roots := range rootsOf {
		res.Dependencies = append(res.Dependencies, &policy.FilterDependency{CodeId: codeID, DependsOn: roots})
	}
	return res
}

func codeIDsOf(filters []*policy.Mquery) []string {
	res := []string{}
	for _, m := range filters {
		res = append(res, m.CodeId)
	}
	return res
}

// recordedRun stands in for the execution of filters. It records each call
// and reports the filters in matches as matched.
type recordedRun struct {
	matches []string
	errs    map[string]error
	calls   [][]string
}

func (r *recordedRun) execute(filters []*policy.Mquery) ([]*policy.Mquery, []error) {
	r.calls = append(r.calls, codeIDsOf(filters))

	var matched []*policy.Mquery
	var errs []error
	for _, m := range filters {
		if slices.Contains(r.matches, m.CodeId) {
			matched = append(matched, m)
		}
		if err := r.errs[m.CodeId]; err != nil {
			errs = append(errs, err)
		}
	}
	return matched, errs
}

func TestNewFilterHierarchy(t *testing.T) {
	t.Run("a filter with a dependency is a child, every other filter is a root", func(t *testing.T) {
		h := newFilterHierarchy(filtersResp(
			[]string{"check-in-unix-group", "is-unix", "check-without-group-filter", "is-windows", "check-in-windows-group"},
			map[string][]string{
				"check-in-unix-group":    {"is-unix"},
				"check-in-windows-group": {"is-windows"},
			},
		))

		assert.Equal(t, []string{"is-unix", "check-without-group-filter", "is-windows"}, codeIDsOf(h.roots))
		assert.Equal(t, []string{"check-in-unix-group", "check-in-windows-group"}, codeIDsOf(h.children))
		assert.Equal(t, map[string][]string{
			"check-in-unix-group":    {"is-unix"},
			"check-in-windows-group": {"is-windows"},
		}, h.rootsOf)
	})

	t.Run("each filter is on one level only", func(t *testing.T) {
		h := newFilterHierarchy(filtersResp(
			[]string{"a", "b", "c", "d"},
			map[string][]string{"b": {"a"}, "d": {"a", "c"}},
		))

		assert.Len(t, append(codeIDsOf(h.roots), codeIDsOf(h.children)...), 4)
		for _, root := range codeIDsOf(h.roots) {
			assert.NotContains(t, codeIDsOf(h.children), root)
		}
	})

	t.Run("without dependencies every filter is a root", func(t *testing.T) {
		h := newFilterHierarchy(filtersResp([]string{"a", "b"}, nil))

		assert.Equal(t, []string{"a", "b"}, codeIDsOf(h.roots))
		assert.Empty(t, h.children)
	})

	t.Run("a dependency without roots leaves the filter a root", func(t *testing.T) {
		h := newFilterHierarchy(filtersResp([]string{"a"}, map[string][]string{"a": {}}))

		assert.Equal(t, []string{"a"}, codeIDsOf(h.roots))
		assert.Empty(t, h.children)
	})

	t.Run("a dependency for a filter that is not in the response adds nothing", func(t *testing.T) {
		h := newFilterHierarchy(filtersResp([]string{"a"}, map[string][]string{"not-sent": {"a"}}))

		assert.Equal(t, []string{"a"}, codeIDsOf(h.roots))
		assert.Empty(t, h.children)
	})
}

func TestRunRootsThenChildren(t *testing.T) {
	hierarchy := newFilterHierarchy(filtersResp(
		[]string{"is-unix", "is-windows", "check-in-unix-group", "check-in-windows-group", "check-in-both-groups"},
		map[string][]string{
			"check-in-unix-group":    {"is-unix"},
			"check-in-windows-group": {"is-windows"},
			"check-in-both-groups":   {"is-unix", "is-windows"},
		},
	))

	t.Run("the roots run first, then only the children of the matched roots", func(t *testing.T) {
		run := &recordedRun{matches: []string{"is-unix", "check-in-unix-group", "check-in-both-groups", "check-in-windows-group"}}

		matched, errs := runRootsThenChildren(hierarchy, run.execute)

		assert.Empty(t, errs)
		assert.Equal(t, [][]string{
			{"is-unix", "is-windows"},
			{"check-in-unix-group", "check-in-both-groups"},
		}, run.calls)
		// check-in-windows-group would match, but it is never executed.
		assert.Equal(t, []string{"is-unix", "check-in-unix-group", "check-in-both-groups"}, codeIDsOf(matched))
	})

	t.Run("no child runs when no root matched", func(t *testing.T) {
		run := &recordedRun{matches: []string{"check-in-unix-group", "check-in-windows-group", "check-in-both-groups"}}

		matched, errs := runRootsThenChildren(hierarchy, run.execute)

		assert.Empty(t, errs)
		assert.Equal(t, [][]string{{"is-unix", "is-windows"}}, run.calls)
		assert.Empty(t, matched)
	})

	t.Run("every child runs when every root matched", func(t *testing.T) {
		run := &recordedRun{matches: []string{"is-unix", "is-windows"}}

		matched, _ := runRootsThenChildren(hierarchy, run.execute)

		assert.Equal(t, [][]string{
			{"is-unix", "is-windows"},
			{"check-in-unix-group", "check-in-windows-group", "check-in-both-groups"},
		}, run.calls)
		// A child that ran still has to match itself.
		assert.Equal(t, []string{"is-unix", "is-windows"}, codeIDsOf(matched))
	})

	t.Run("a child never runs in the same step as its root", func(t *testing.T) {
		run := &recordedRun{matches: []string{"is-unix", "is-windows"}}

		runRootsThenChildren(hierarchy, run.execute)

		assert.Len(t, run.calls, 2)
		for child := range hierarchy.rootsOf {
			assert.NotContains(t, run.calls[0], child)
		}
	})

	t.Run("the errors of both levels are returned", func(t *testing.T) {
		rootErr, childErr := errors.New("root timed out"), errors.New("child timed out")
		run := &recordedRun{
			matches: []string{"is-unix"},
			errs:    map[string]error{"is-windows": rootErr, "check-in-unix-group": childErr},
		}

		_, errs := runRootsThenChildren(hierarchy, run.execute)

		assert.Equal(t, []error{rootErr, childErr}, errs)
	})

	t.Run("there are two levels only: a child of a child never runs", func(t *testing.T) {
		nested := newFilterHierarchy(filtersResp(
			[]string{"group", "check", "under-the-check"},
			map[string][]string{"check": {"group"}, "under-the-check": {"check"}},
		))
		run := &recordedRun{matches: []string{"group", "check", "under-the-check"}}

		matched, _ := runRootsThenChildren(nested, run.execute)

		assert.Equal(t, [][]string{{"group"}, {"check"}}, run.calls)
		assert.Equal(t, []string{"group", "check"}, codeIDsOf(matched))
	})

	t.Run("without children there is one step", func(t *testing.T) {
		flat := newFilterHierarchy(filtersResp([]string{"a", "b"}, nil))
		run := &recordedRun{matches: []string{"a"}}

		matched, _ := runRootsThenChildren(flat, run.execute)

		assert.Equal(t, [][]string{{"a", "b"}}, run.calls)
		assert.Equal(t, []string{"a"}, codeIDsOf(matched))
	})
}
