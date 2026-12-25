// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package executor

import (
	"context"
	"slices"
	"time"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/utils/stringx"
)

// ExecuteFilterQueriesWithDependencies runs the asset filters of a
// GetPolicyFiltersV2 response and returns the ones that match.
//
// The filters are a hierarchy, and they run level by level.
//
// The first level: the filters that depend on no other filter. These are the
// group filters, and every other filter that has no group filter in front of
// it. Every one of them runs.
//
// Each next level: the filters that did not run yet and that depend on a
// filter that matched (see policy.Bundle.AssetFilterDependencies). One
// matched filter is enough. It ends when no filter is left that can run.
//
// A filter runs once at most. A filter whose dependencies did not match does
// not run at all, and neither does a filter that depends only on it. The
// number of levels is not fixed: a filter can depend on a filter that depends
// on another one.
//
// Dependencies must not form a cycle, and the ones that cnspec computes
// cannot. For a response that has one, each filter of the cycle runs in the
// first level: a filter that runs without need changes nothing, and a filter
// that never runs hides its checks from the asset.
//
// The resolver matches a group only by a filter the client sends back as
// matched. A group filter that did not match, for any reason (it is false, it
// did not compile, it ended in an error, or it is not in the list), cannot
// make its group match, so the filters of its checks and queries have no
// effect.
//
// The matched filters must be resolved with the V2 filter rules (the mql
// feature PolicyFiltersV2 in the context of the resolver). With the V1 rules,
// a filter that is skipped here can decide if the resolver looks at a policy.
func ExecuteFilterQueriesWithDependencies(ctx context.Context, runtime llx.Runtime, filters *policy.GetPolicyFiltersV2Resp, timeout time.Duration) ([]*policy.Mquery, []error) {
	run := filterRun{ctx: ctx, runtime: runtime, timeout: timeout}
	return ExecuteFilterQueriesByLevel(filters, run.execute)
}

// ExecuteFilterQueriesByLevel is ExecuteFilterQueriesWithDependencies with the
// function that runs the filters of one level. It calls the function for the
// first level, and then for each next level that has a filter to run. A
// caller uses it to do work before a level runs: a scan installs the
// providers that the filters of the level read.
func ExecuteFilterQueriesByLevel(filters *policy.GetPolicyFiltersV2Resp, execute ExecuteFilters) ([]*policy.Mquery, []error) {
	return runLevelByLevel(newFilterHierarchy(filters), execute)
}

// filterRun executes a list of filters on one asset.
type filterRun struct {
	ctx     context.Context
	runtime llx.Runtime
	timeout time.Duration
}

func (r filterRun) execute(filters []*policy.Mquery) ([]*policy.Mquery, []error) {
	return ExecuteFilterQueries(r.ctx, r.runtime, filters, r.timeout)
}

// ExecuteFilters executes the given filters and returns the ones that match.
type ExecuteFilters func(filters []*policy.Mquery) ([]*policy.Mquery, []error)

// runLevelByLevel executes the first level, and then each next level, until
// no filter is left that can run. It returns the matched filters of every
// level.
func runLevelByLevel(hierarchy filterHierarchy, execute ExecuteFilters) ([]*policy.Mquery, []error) {
	var matched []*policy.Mquery
	var errs []error
	// The code IDs of the filters that ran. A filter runs once.
	ran := map[string]bool{}

	level := hierarchy.firstLevel()
	for len(level) > 0 {
		levelMatched, levelErrs := execute(level)
		log.Debug().Int("filters", len(level)).Int("matched", len(levelMatched)).Msg("filter queries of one level")

		matched = append(matched, levelMatched...)
		errs = append(errs, levelErrs...)
		markAsRan(ran, level)
		level = hierarchy.nextLevel(matched, ran)
	}
	log.Debug().Int("received", len(hierarchy.filters)).Int("run", len(ran)).Int("matched", len(matched)).Msg("filter queries of all levels")
	return matched, errs
}

func markAsRan(ran map[string]bool, filters []*policy.Mquery) {
	for _, m := range filters {
		ran[m.CodeId] = true
	}
}

// filterHierarchy has the asset filters of a GetPolicyFiltersV2 response and
// what each of them depends on.
type filterHierarchy struct {
	// filters are the filters of the response, in its order.
	filters []*policy.Mquery
	// dependsOn has, for a filter by its code ID, the code IDs of the filters
	// it depends on. One matched filter of them is enough for it to run. A
	// filter without an entry, or with an empty one, depends on nothing.
	dependsOn map[string][]string
}

func newFilterHierarchy(filters *policy.GetPolicyFiltersV2Resp) filterHierarchy {
	res := filterHierarchy{filters: filters.GetFilters(), dependsOn: map[string][]string{}}
	for _, d := range filters.GetDependencies() {
		res.dependsOn[d.CodeId] = d.DependsOn
	}
	res.breakCycles()
	return res
}

// breakCycles removes the dependencies of each filter that is in a cycle, so
// that it runs in the first level. It finds all of them before it removes
// any, because the filters of one cycle show the cycle only together.
func (h filterHierarchy) breakCycles() {
	var inCycle []string
	for codeID := range h.dependsOn {
		if h.dependsOnItself(codeID) {
			inCycle = append(inCycle, codeID)
		}
	}
	for _, codeID := range inCycle {
		log.Warn().Str("codeId", codeID).Msg("an asset filter depends on itself, it runs without its dependencies")
		delete(h.dependsOn, codeID)
	}
}

// dependsOnItself reports if the dependencies of the filter lead back to it,
// directly or through other filters.
func (h filterHierarchy) dependsOnItself(codeID string) bool {
	seen := map[string]bool{}
	todo := slices.Clone(h.dependsOn[codeID])
	for len(todo) > 0 {
		cur := todo[0]
		todo = todo[1:]
		if cur == codeID {
			return true
		}
		if !seen[cur] {
			seen[cur] = true
			todo = append(todo, h.dependsOn[cur]...)
		}
	}
	return false
}

// firstLevel returns the filters that depend on no other filter.
func (h filterHierarchy) firstLevel() []*policy.Mquery {
	var res []*policy.Mquery
	for _, m := range h.filters {
		if len(h.dependsOn[m.CodeId]) == 0 {
			res = append(res, m)
		}
	}
	return res
}

// nextLevel returns the filters that can run now:
//
//	it did not run yet, and
//	a filter it depends on matched.
func (h filterHierarchy) nextLevel(matched []*policy.Mquery, ran map[string]bool) []*policy.Mquery {
	matchedCodeIDs := make([]string, len(matched))
	for i, m := range matched {
		matchedCodeIDs[i] = m.CodeId
	}

	var res []*policy.Mquery
	for _, m := range h.filters {
		if !ran[m.CodeId] && stringx.ContainsAnyOf(matchedCodeIDs, h.dependsOn[m.CodeId]...) {
			res = append(res, m)
		}
	}
	return res
}
