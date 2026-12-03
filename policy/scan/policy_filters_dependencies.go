// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"errors"
	"strings"
	"time"

	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/executor"
	"go.mondoo.com/mql"
)

// matchingFilters runs the asset filters against the asset and returns the
// ones that match.
//
// The server switches the PolicyFiltersV2 feature on for a scope. With it, the
// scan uses the dependencies between the filters and skips a filter when no
// filter it depends on matched. Without it, the scan evaluates every filter,
// as it always did.
func (s *localAssetScanner) matchingFilters(filters *policy.PolicyFilters, timeout time.Duration) ([]*policy.Mquery, error) {
	if !mql.GetFeatures(s.job.Ctx).IsActive(mql.PolicyFiltersV2) {
		return s.UpdateFilters(&policy.Mqueries{Items: filters.Items}, timeout)
	}
	return s.updateFiltersWithDependencies(filters, timeout)
}

// updateFiltersWithDependencies is UpdateFilters for filters that carry
// dependencies.
func (s *localAssetScanner) updateFiltersWithDependencies(filters *policy.PolicyFilters, timeout time.Duration) ([]*policy.Mquery, error) {
	dependsOn := make(map[string][]string, len(filters.Dependencies))
	for _, d := range filters.Dependencies {
		dependsOn[d.CodeId] = d.DependsOn
	}

	queries, errs := executor.ExecuteFilterQueriesWithDependencies(s.job.Ctx, s.Runtime,
		executor.AssetFilters{Filters: filters.Items, DependsOn: dependsOn}, timeout)

	var err error
	if len(errs) != 0 {
		w := strings.Builder{}
		for i := range errs {
			w.WriteString(errs[i].Error() + "\n")
		}
		err = errors.New("received multiple errors: " + w.String())
	}

	return queries, err
}
