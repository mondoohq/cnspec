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

func TestFilterHierarchy_FirstLevel(t *testing.T) {
	t.Run("a filter without a dependency is in the first level", func(t *testing.T) {
		h := newFilterHierarchy(unixAndWindowsFilters)

		assert.Equal(t, []*policy.Mquery{isUnix, isWindows, checkWithNoGroupRoot}, h.firstLevel())
	})

	t.Run("without dependencies every filter is in the first level", func(t *testing.T) {
		h := newFilterHierarchy(&policy.GetPolicyFiltersV2Resp{Filters: []*policy.Mquery{isUnix, checkInUnixGroup}})

		assert.Equal(t, []*policy.Mquery{isUnix, checkInUnixGroup}, h.firstLevel())
	})

	t.Run("a dependency that names no filter leaves the filter in the first level", func(t *testing.T) {
		h := newFilterHierarchy(&policy.GetPolicyFiltersV2Resp{
			Filters:      []*policy.Mquery{checkInUnixGroup},
			Dependencies: []*policy.FilterDependency{{CodeId: "check-in-unix-group"}},
		})

		assert.Equal(t, []*policy.Mquery{checkInUnixGroup}, h.firstLevel())
	})

	t.Run("a dependency for a filter that is not in the response adds no filter", func(t *testing.T) {
		h := newFilterHierarchy(&policy.GetPolicyFiltersV2Resp{
			Filters:      []*policy.Mquery{isUnix},
			Dependencies: []*policy.FilterDependency{{CodeId: "not-in-the-response", DependsOn: []string{"is-unix"}}},
		})

		assert.Equal(t, []*policy.Mquery{isUnix}, h.firstLevel())
		assert.Empty(t, h.nextLevel([]*policy.Mquery{isUnix}, map[string]bool{"is-unix": true}))
	})
}

func TestFilterHierarchy_NextLevel(t *testing.T) {
	h := newFilterHierarchy(unixAndWindowsFilters)
	firstLevelRan := map[string]bool{"is-unix": true, "is-windows": true, "check-in-group-without-filters": true}

	t.Run("the filters that depend on a matched filter", func(t *testing.T) {
		next := h.nextLevel([]*policy.Mquery{isUnix}, firstLevelRan)

		assert.Equal(t, []*policy.Mquery{checkInUnixGroup, checkInBothGroups}, next)
	})

	t.Run("no filter when nothing matched", func(t *testing.T) {
		assert.Empty(t, h.nextLevel(nil, firstLevelRan))
	})

	t.Run("a filter that ran is not in a level again", func(t *testing.T) {
		ran := map[string]bool{"is-unix": true, "is-windows": true, "check-in-group-without-filters": true, "check-in-unix-group": true}

		next := h.nextLevel([]*policy.Mquery{isUnix}, ran)

		assert.Equal(t, []*policy.Mquery{checkInBothGroups}, next)
	})
}

func TestRunLevelByLevel(t *testing.T) {
	hierarchy := newFilterHierarchy(unixAndWindowsFilters)
	firstLevel := []*policy.Mquery{isUnix, isWindows, checkWithNoGroupRoot}

	t.Run("the first level runs first, then only the filters under a matched filter", func(t *testing.T) {
		// checkInWindowsGroup would match, but the filter above it does not.
		run := &recordedRun{matches: map[*policy.Mquery]bool{
			isUnix: true, checkInUnixGroup: true, checkInBothGroups: true, checkInWindowsGroup: true,
		}}

		matched, errs := runLevelByLevel(hierarchy, run.execute)

		assert.Empty(t, errs)
		assert.Equal(t, [][]*policy.Mquery{
			firstLevel,
			{checkInUnixGroup, checkInBothGroups},
		}, run.steps)
		assert.Equal(t, []*policy.Mquery{isUnix, checkInUnixGroup, checkInBothGroups}, matched)
	})

	t.Run("no dependent filter runs when no filter above it matched", func(t *testing.T) {
		run := &recordedRun{matches: map[*policy.Mquery]bool{
			checkWithNoGroupRoot: true, checkInUnixGroup: true, checkInWindowsGroup: true, checkInBothGroups: true,
		}}

		matched, errs := runLevelByLevel(hierarchy, run.execute)

		assert.Empty(t, errs)
		assert.Equal(t, [][]*policy.Mquery{firstLevel}, run.steps)
		assert.Equal(t, []*policy.Mquery{checkWithNoGroupRoot}, matched)
	})

	t.Run("every dependent filter runs when every filter above matched, and it still has to match itself", func(t *testing.T) {
		run := &recordedRun{matches: map[*policy.Mquery]bool{isUnix: true, isWindows: true}}

		matched, errs := runLevelByLevel(hierarchy, run.execute)

		assert.Empty(t, errs)
		assert.Equal(t, [][]*policy.Mquery{
			firstLevel,
			{checkInUnixGroup, checkInWindowsGroup, checkInBothGroups},
		}, run.steps)
		assert.Equal(t, []*policy.Mquery{isUnix, isWindows}, matched)
	})

	t.Run("the errors of every level are returned", func(t *testing.T) {
		firstErr, secondErr := errors.New("first level timed out"), errors.New("second level timed out")
		run := &recordedRun{
			matches: map[*policy.Mquery]bool{isUnix: true},
			errs:    map[*policy.Mquery]error{isWindows: firstErr, checkInUnixGroup: secondErr},
		}

		_, errs := runLevelByLevel(hierarchy, run.execute)

		assert.Equal(t, []error{firstErr, secondErr}, errs)
	})

	t.Run("without dependencies there is one step", func(t *testing.T) {
		flat := newFilterHierarchy(&policy.GetPolicyFiltersV2Resp{Filters: []*policy.Mquery{isUnix, isWindows}})
		run := &recordedRun{matches: map[*policy.Mquery]bool{isUnix: true}}

		matched, _ := runLevelByLevel(flat, run.execute)

		assert.Equal(t, [][]*policy.Mquery{{isUnix, isWindows}}, run.steps)
		assert.Equal(t, []*policy.Mquery{isUnix}, matched)
	})
}

// A group, a nested policy in it with its own group, a check in that group,
// and a variant of that check: four filters, each one under the one before.
var (
	group    = &policy.Mquery{CodeId: "group"}
	subGroup = &policy.Mquery{CodeId: "sub-group"}
	check    = &policy.Mquery{CodeId: "check"}
	variant  = &policy.Mquery{CodeId: "variant"}
	fourDeep = &policy.GetPolicyFiltersV2Resp{
		Filters: []*policy.Mquery{variant, check, subGroup, group},
		Dependencies: []*policy.FilterDependency{
			{CodeId: "sub-group", DependsOn: []string{"group"}},
			{CodeId: "check", DependsOn: []string{"sub-group"}},
			{CodeId: "variant", DependsOn: []string{"check"}},
		},
	}
)

func TestRunLevelByLevel_MoreThanTwoLevels(t *testing.T) {
	t.Run("each level runs after the level above it matched", func(t *testing.T) {
		run := &recordedRun{matches: map[*policy.Mquery]bool{group: true, subGroup: true, check: true, variant: true}}

		matched, errs := runLevelByLevel(newFilterHierarchy(fourDeep), run.execute)

		assert.Empty(t, errs)
		assert.Equal(t, [][]*policy.Mquery{{group}, {subGroup}, {check}, {variant}}, run.steps)
		assert.Equal(t, []*policy.Mquery{group, subGroup, check, variant}, matched)
	})

	t.Run("a level that does not match stops everything below it", func(t *testing.T) {
		// check and variant would match, but subGroup does not.
		run := &recordedRun{matches: map[*policy.Mquery]bool{group: true, check: true, variant: true}}

		matched, errs := runLevelByLevel(newFilterHierarchy(fourDeep), run.execute)

		assert.Empty(t, errs)
		assert.Equal(t, [][]*policy.Mquery{{group}, {subGroup}}, run.steps)
		assert.Equal(t, []*policy.Mquery{group}, matched)
	})

	t.Run("a filter under filters of two levels runs once, as soon as one of them matched", func(t *testing.T) {
		// underBoth depends on group (level 1) and on check (level 2). group
		// matches, so it runs in level 2 and not again after check matched.
		underBoth := &policy.Mquery{CodeId: "under-both"}
		h := newFilterHierarchy(&policy.GetPolicyFiltersV2Resp{
			Filters: []*policy.Mquery{group, check, underBoth},
			Dependencies: []*policy.FilterDependency{
				{CodeId: "check", DependsOn: []string{"group"}},
				{CodeId: "under-both", DependsOn: []string{"group", "check"}},
			},
		})
		run := &recordedRun{matches: map[*policy.Mquery]bool{group: true, check: true, underBoth: true}}

		matched, _ := runLevelByLevel(h, run.execute)

		assert.Equal(t, [][]*policy.Mquery{{group}, {check, underBoth}}, run.steps)
		assert.Equal(t, []*policy.Mquery{group, check, underBoth}, matched)
	})

	t.Run("a filter under filters of two levels runs later when only the lower one matched", func(t *testing.T) {
		// underEither depends on other (level 1, does not match) and on check
		// (level 2, matches). It runs in level 3.
		other := &policy.Mquery{CodeId: "other"}
		underEither := &policy.Mquery{CodeId: "under-either"}
		h := newFilterHierarchy(&policy.GetPolicyFiltersV2Resp{
			Filters: []*policy.Mquery{group, other, check, underEither},
			Dependencies: []*policy.FilterDependency{
				{CodeId: "check", DependsOn: []string{"group"}},
				{CodeId: "under-either", DependsOn: []string{"other", "check"}},
			},
		})
		run := &recordedRun{matches: map[*policy.Mquery]bool{group: true, check: true, underEither: true}}

		matched, _ := runLevelByLevel(h, run.execute)

		assert.Equal(t, [][]*policy.Mquery{{group, other}, {check}, {underEither}}, run.steps)
		assert.Equal(t, []*policy.Mquery{group, check, underEither}, matched)
	})
}

// Dependencies must not form a cycle. A response that has one must not hide
// filters: each filter of the cycle runs in the first level, as a filter
// without a dependency.
func TestRunLevelByLevel_Cycles(t *testing.T) {
	first := &policy.Mquery{CodeId: "first"}
	second := &policy.Mquery{CodeId: "second"}
	third := &policy.Mquery{CodeId: "third"}

	t.Run("two filters that depend on each other run in the first level", func(t *testing.T) {
		h := newFilterHierarchy(&policy.GetPolicyFiltersV2Resp{
			Filters: []*policy.Mquery{group, first, second},
			Dependencies: []*policy.FilterDependency{
				{CodeId: "first", DependsOn: []string{"second"}},
				{CodeId: "second", DependsOn: []string{"first"}},
			},
		})
		run := &recordedRun{matches: map[*policy.Mquery]bool{first: true}}

		matched, _ := runLevelByLevel(h, run.execute)

		assert.Equal(t, [][]*policy.Mquery{{group, first, second}}, run.steps)
		assert.Equal(t, []*policy.Mquery{first}, matched)
	})

	t.Run("three filters in a ring run in the first level", func(t *testing.T) {
		h := newFilterHierarchy(&policy.GetPolicyFiltersV2Resp{
			Filters: []*policy.Mquery{first, second, third},
			Dependencies: []*policy.FilterDependency{
				{CodeId: "first", DependsOn: []string{"third"}},
				{CodeId: "second", DependsOn: []string{"first"}},
				{CodeId: "third", DependsOn: []string{"second"}},
			},
		})
		run := &recordedRun{}

		runLevelByLevel(h, run.execute)

		assert.Equal(t, [][]*policy.Mquery{{first, second, third}}, run.steps)
	})

	t.Run("a filter that depends on itself runs in the first level", func(t *testing.T) {
		h := newFilterHierarchy(&policy.GetPolicyFiltersV2Resp{
			Filters:      []*policy.Mquery{group, first},
			Dependencies: []*policy.FilterDependency{{CodeId: "first", DependsOn: []string{"first", "group"}}},
		})
		run := &recordedRun{}

		runLevelByLevel(h, run.execute)

		assert.Equal(t, [][]*policy.Mquery{{group, first}}, run.steps)
	})

	// third is under the cycle of first and second, and not in it. It keeps
	// its dependency and runs after first matched.
	t.Run("a filter under a cycle keeps its dependency", func(t *testing.T) {
		h := newFilterHierarchy(&policy.GetPolicyFiltersV2Resp{
			Filters: []*policy.Mquery{first, second, third},
			Dependencies: []*policy.FilterDependency{
				{CodeId: "first", DependsOn: []string{"second"}},
				{CodeId: "second", DependsOn: []string{"first"}},
				{CodeId: "third", DependsOn: []string{"first"}},
			},
		})
		run := &recordedRun{matches: map[*policy.Mquery]bool{first: true, third: true}}

		matched, _ := runLevelByLevel(h, run.execute)

		assert.Equal(t, [][]*policy.Mquery{{first, second}, {third}}, run.steps)
		assert.Equal(t, []*policy.Mquery{first, third}, matched)
	})

	// A chain is not a cycle: nothing changes for it.
	t.Run("a chain of four filters has no cycle", func(t *testing.T) {
		h := newFilterHierarchy(fourDeep)

		assert.Equal(t, map[string][]string{
			"sub-group": {"group"},
			"check":     {"sub-group"},
			"variant":   {"check"},
		}, h.dependsOn)
	})
}
