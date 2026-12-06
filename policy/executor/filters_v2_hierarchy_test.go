// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package executor

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy"
)

// The filters of a policy with a unix group and a windows group. The first
// three checks have a filter of their own, in the group their name says.
var (
	isUnix               = &policy.Mquery{CodeId: "is-unix"}
	isWindows            = &policy.Mquery{CodeId: "is-windows"}
	checkInUnixGroup     = &policy.Mquery{CodeId: "check-in-unix-group"}
	checkInWindowsGroup  = &policy.Mquery{CodeId: "check-in-windows-group"}
	checkInBothGroups    = &policy.Mquery{CodeId: "check-in-both-groups"}
	checkWithNoGroupRoot = &policy.Mquery{CodeId: "check-in-group-without-filters"}

	unixAndWindowsFilters = &policy.GetPolicyFiltersV2Resp{
		// The children are first, to show that the order in the response
		// does not decide the level.
		Filters: []*policy.Mquery{checkInUnixGroup, checkInWindowsGroup, checkInBothGroups, isUnix, isWindows, checkWithNoGroupRoot},
		Dependencies: []*policy.FilterDependency{
			{CodeId: "check-in-unix-group", DependsOn: []string{"is-unix"}},
			{CodeId: "check-in-windows-group", DependsOn: []string{"is-windows"}},
			{CodeId: "check-in-both-groups", DependsOn: []string{"is-unix", "is-windows"}},
		},
	}
)

// recordedRun stands in for the execution of filters. It records the filters
// of each step, and it reports the filters in matches as matched.
type recordedRun struct {
	matches map[*policy.Mquery]bool
	errs    map[*policy.Mquery]error
	steps   [][]*policy.Mquery
}

func (r *recordedRun) execute(filters []*policy.Mquery) ([]*policy.Mquery, []error) {
	r.steps = append(r.steps, filters)

	var matched []*policy.Mquery
	var errs []error
	for _, m := range filters {
		if r.matches[m] {
			matched = append(matched, m)
		}
		if r.errs[m] != nil {
			errs = append(errs, r.errs[m])
		}
	}
	return matched, errs
}

func TestNewFilterHierarchy(t *testing.T) {
	t.Run("a filter with a dependency is a child, every other filter is a root", func(t *testing.T) {
		h := newFilterHierarchy(unixAndWindowsFilters)

		assert.Equal(t, []*policy.Mquery{isUnix, isWindows, checkWithNoGroupRoot}, h.roots)
		assert.Equal(t, []*policy.Mquery{checkInUnixGroup, checkInWindowsGroup, checkInBothGroups}, h.children)
		assert.Equal(t, map[string][]string{
			"check-in-unix-group":    {"is-unix"},
			"check-in-windows-group": {"is-windows"},
			"check-in-both-groups":   {"is-unix", "is-windows"},
		}, h.rootsOf)
	})

	t.Run("without dependencies every filter is a root", func(t *testing.T) {
		h := newFilterHierarchy(&policy.GetPolicyFiltersV2Resp{Filters: []*policy.Mquery{isUnix, checkInUnixGroup}})

		assert.Equal(t, []*policy.Mquery{isUnix, checkInUnixGroup}, h.roots)
		assert.Empty(t, h.children)
	})

	t.Run("a dependency without roots leaves the filter a root", func(t *testing.T) {
		h := newFilterHierarchy(&policy.GetPolicyFiltersV2Resp{
			Filters:      []*policy.Mquery{checkInUnixGroup},
			Dependencies: []*policy.FilterDependency{{CodeId: "check-in-unix-group"}},
		})

		assert.Equal(t, []*policy.Mquery{checkInUnixGroup}, h.roots)
		assert.Empty(t, h.children)
	})

	t.Run("a dependency for a filter that is not in the response adds no filter", func(t *testing.T) {
		h := newFilterHierarchy(&policy.GetPolicyFiltersV2Resp{
			Filters:      []*policy.Mquery{isUnix},
			Dependencies: []*policy.FilterDependency{{CodeId: "not-in-the-response", DependsOn: []string{"is-unix"}}},
		})

		assert.Equal(t, []*policy.Mquery{isUnix}, h.roots)
		assert.Empty(t, h.children)
	})
}

func TestRunRootsThenChildren(t *testing.T) {
	hierarchy := newFilterHierarchy(unixAndWindowsFilters)
	roots := []*policy.Mquery{isUnix, isWindows, checkWithNoGroupRoot}

	t.Run("the roots run first, then only the children of the matched roots", func(t *testing.T) {
		// checkInWindowsGroup would match, but its root does not.
		run := &recordedRun{matches: map[*policy.Mquery]bool{
			isUnix: true, checkInUnixGroup: true, checkInBothGroups: true, checkInWindowsGroup: true,
		}}

		matched, errs := runRootsThenChildren(hierarchy, run.execute)

		assert.Empty(t, errs)
		assert.Equal(t, [][]*policy.Mquery{
			roots,
			{checkInUnixGroup, checkInBothGroups},
		}, run.steps)
		assert.Equal(t, []*policy.Mquery{isUnix, checkInUnixGroup, checkInBothGroups}, matched)
	})

	t.Run("no child runs when no root above it matched", func(t *testing.T) {
		run := &recordedRun{matches: map[*policy.Mquery]bool{
			checkWithNoGroupRoot: true, checkInUnixGroup: true, checkInWindowsGroup: true, checkInBothGroups: true,
		}}

		matched, errs := runRootsThenChildren(hierarchy, run.execute)

		assert.Empty(t, errs)
		assert.Equal(t, [][]*policy.Mquery{roots}, run.steps)
		assert.Equal(t, []*policy.Mquery{checkWithNoGroupRoot}, matched)
	})

	t.Run("every child runs when every root matched, and it still has to match itself", func(t *testing.T) {
		run := &recordedRun{matches: map[*policy.Mquery]bool{isUnix: true, isWindows: true}}

		matched, errs := runRootsThenChildren(hierarchy, run.execute)

		assert.Empty(t, errs)
		assert.Equal(t, [][]*policy.Mquery{
			roots,
			{checkInUnixGroup, checkInWindowsGroup, checkInBothGroups},
		}, run.steps)
		assert.Equal(t, []*policy.Mquery{isUnix, isWindows}, matched)
	})

	t.Run("the errors of both levels are returned", func(t *testing.T) {
		rootErr, childErr := errors.New("root timed out"), errors.New("child timed out")
		run := &recordedRun{
			matches: map[*policy.Mquery]bool{isUnix: true},
			errs:    map[*policy.Mquery]error{isWindows: rootErr, checkInUnixGroup: childErr},
		}

		_, errs := runRootsThenChildren(hierarchy, run.execute)

		assert.Equal(t, []error{rootErr, childErr}, errs)
	})

	t.Run("there are two levels only: a child of a child never runs", func(t *testing.T) {
		group := &policy.Mquery{CodeId: "group"}
		check := &policy.Mquery{CodeId: "check"}
		underTheCheck := &policy.Mquery{CodeId: "under-the-check"}
		nested := newFilterHierarchy(&policy.GetPolicyFiltersV2Resp{
			Filters: []*policy.Mquery{group, check, underTheCheck},
			Dependencies: []*policy.FilterDependency{
				{CodeId: "check", DependsOn: []string{"group"}},
				{CodeId: "under-the-check", DependsOn: []string{"check"}},
			},
		})
		run := &recordedRun{matches: map[*policy.Mquery]bool{group: true, check: true, underTheCheck: true}}

		matched, _ := runRootsThenChildren(nested, run.execute)

		assert.Equal(t, [][]*policy.Mquery{{group}, {check}}, run.steps)
		assert.Equal(t, []*policy.Mquery{group, check}, matched)
	})

	t.Run("without children there is one step", func(t *testing.T) {
		flat := newFilterHierarchy(&policy.GetPolicyFiltersV2Resp{Filters: []*policy.Mquery{isUnix, isWindows}})
		run := &recordedRun{matches: map[*policy.Mquery]bool{isUnix: true}}

		matched, _ := runRootsThenChildren(flat, run.execute)

		assert.Equal(t, [][]*policy.Mquery{{isUnix, isWindows}}, run.steps)
		assert.Equal(t, []*policy.Mquery{isUnix}, matched)
	})
}
