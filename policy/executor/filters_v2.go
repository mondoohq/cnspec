// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package executor

import (
	"context"
	"time"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/utils/stringx"
)

// ExecuteFilterQueriesWithDependencies runs the asset filters of a
// GetPolicyFiltersV2 response and returns the ones that match.
//
// The filters are a hierarchy of two levels, and they run level by level.
//
// Level 1, the roots: the group filters, and every other filter that has no
// group filter in front of it. Every root runs.
//
// Level 2, the children: the filters of the checks and queries of a group
// with filters (see policy.Bundle.AssetFilterDependencies). A child runs only
// when a root above it matched. A child whose roots did not match does not
// run at all.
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
	return ExecuteFilterQueriesByLevel(ctx, runtime, filters, timeout, installedSchemas{})
}

// FilterSchemas makes the resource schemas available that asset filters need
// to compile: the schemas of the providers the filters read.
type FilterSchemas interface {
	// EnsureSchemasOfFilters gets the filters of one level, before that level
	// runs. An error stops the level.
	EnsureSchemasOfFilters(filters []*policy.Mquery) error
}

// installedSchemas is for a run with the schemas that are installed.
type installedSchemas struct{}

func (installedSchemas) EnsureSchemasOfFilters([]*policy.Mquery) error { return nil }

// ExecuteFilterQueriesByLevel is ExecuteFilterQueriesWithDependencies for a
// client that installs the schemas of providers when a filter needs them.
// Each level asks for the schemas of its filters before it runs:
//
//  1. the schemas of the roots, then the roots
//  2. the schemas of the children of matched roots, then those children
//
// A child that does not run asks for nothing. So a provider that only the
// filters of checks and queries read is installed only for an asset whose
// group filter matched.
func ExecuteFilterQueriesByLevel(ctx context.Context, runtime llx.Runtime, filters *policy.GetPolicyFiltersV2Resp, timeout time.Duration, schemas FilterSchemas) ([]*policy.Mquery, []error) {
	run := filterRun{ctx: ctx, runtime: runtime, timeout: timeout, providers: filters.GetProviders()}
	level := filterLevel{schemas: schemas, execute: run.execute}
	return runRootsThenChildren(newFilterHierarchy(filters), level.run)
}

// filterLevel runs the filters of one level: it makes their schemas
// available, and then it executes them.
type filterLevel struct {
	schemas FilterSchemas
	execute executeFilters
}

func (l filterLevel) run(filters []*policy.Mquery) ([]*policy.Mquery, []error) {
	if err := l.schemas.EnsureSchemasOfFilters(filters); err != nil {
		return nil, []error{err}
	}
	return l.execute(filters)
}

// filterRun executes a list of filters on one asset.
type filterRun struct {
	ctx     context.Context
	runtime llx.Runtime
	timeout time.Duration
	// providers has the providers of each filter by code ID, for the filters
	// whose providers the service knows.
	providers map[string]*policy.QueryProviders
}

func (r filterRun) execute(filters []*policy.Mquery) ([]*policy.Mquery, []error) {
	r.warnOfKnownFiltersThatDoNotCompile(filters)
	return ExecuteFilterQueries(r.ctx, r.runtime, filters, r.timeout)
}

// executeFilters executes the given filters and returns the ones that match.
type executeFilters func(filters []*policy.Mquery) ([]*policy.Mquery, []error)

// runRootsThenChildren executes the roots, and then the children that are
// under a matched root. It returns the matched filters of both levels.
func runRootsThenChildren(hierarchy filterHierarchy, execute executeFilters) ([]*policy.Mquery, []error) {
	matchedRoots, errs := execute(hierarchy.roots)

	children := hierarchy.childrenOf(matchedRoots)
	log.Debug().
		Int("roots", len(hierarchy.roots)).
		Int("children", len(hierarchy.children)).
		Int("childrenOfMatchedRoots", len(children)).
		Msg("filter queries by level")
	if len(children) == 0 {
		return matchedRoots, errs
	}

	matchedChildren, childErrs := execute(children)
	return append(matchedRoots, matchedChildren...), append(errs, childErrs...)
}

// filterHierarchy has the asset filters of a GetPolicyFiltersV2 response by
// level.
type filterHierarchy struct {
	// roots are the filters without a dependency. They run first.
	roots []*policy.Mquery
	// children are the filters with a dependency. They run after the roots.
	children []*policy.Mquery
	// rootsOf has, for each child by code ID, the code IDs of the roots it is
	// under. One matched root is enough for the child to run.
	rootsOf map[string][]string
}

// newFilterHierarchy puts each filter of the response on its level.
//
//	no dependency  -> root:  runs first
//	has dependency -> child: runs after, when one of its roots matched
func newFilterHierarchy(filters *policy.GetPolicyFiltersV2Resp) filterHierarchy {
	res := filterHierarchy{rootsOf: map[string][]string{}}

	// 1. Remember the roots of each child: child code ID -> root code IDs.
	for _, d := range filters.GetDependencies() {
		res.rootsOf[d.CodeId] = d.DependsOn
	}

	// 2. Sort the filters into the two levels.
	for _, m := range filters.GetFilters() {
		// Nothing above this filter: it is a root.
		// An entry with an empty list also counts as "nothing above".
		if len(res.rootsOf[m.CodeId]) == 0 {
			res.roots = append(res.roots, m)
		} else {
			res.children = append(res.children, m)
		}
	}
	return res
}

// childrenOf returns the children that are under one of the matched roots.
// There are two levels only: a child that names another child as its root
// never runs, because that child is not among the matched roots.
func (h filterHierarchy) childrenOf(matchedRoots []*policy.Mquery) []*policy.Mquery {
	matchedCodeIDs := make([]string, len(matchedRoots))
	for i, m := range matchedRoots {
		matchedCodeIDs[i] = m.CodeId
	}

	var res []*policy.Mquery
	for _, m := range h.children {
		if stringx.ContainsAnyOf(matchedCodeIDs, h.rootsOf[m.CodeId]...) {
			res = append(res, m)
		}
	}
	return res
}
