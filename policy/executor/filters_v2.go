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
// The unconditional filters run first. A dependent filter runs only when a
// filter it depends on matched: the filter of a check or query depends on the
// filters of its group (see policy.Bundle.AssetFilterDependencies).
//
// The resolver matches a group only by a filter the client sends back as
// matched. A group filter that did not match, for any reason (it is false, it
// did not compile, it ended in an error, or it is not in the list), cannot
// make its group match, so the resolver adds none of its checks and queries.
//
// A filter that is skipped here is not among the matched filters. The
// resolver also uses the matched filters to decide if it looks at a policy
// and if it accepts the asset, so a skipped filter can change that (see
// policy.Bundle.AssetFilterDependencies for the cases).
func ExecuteFilterQueriesWithDependencies(ctx context.Context, runtime llx.Runtime, filters *policy.GetPolicyFiltersV2Resp, timeout time.Duration) ([]*policy.Mquery, []error) {
	dependsOn := dependsOnByCodeID(filters.GetDependencies())
	unconditional, dependent := byDependency(filters.GetFilters(), dependsOn)
	matched, errs := ExecuteFilterQueries(ctx, runtime, unconditional, timeout)

	applicable := applicableFilters(dependent, matched, dependsOn)
	log.Debug().
		Int("unconditional", len(unconditional)).
		Int("dependent", len(dependent)).
		Int("dependentApplicable", len(applicable)).
		Msg("filter queries by dependency")
	if len(applicable) == 0 {
		return matched, errs
	}

	dependentMatched, dependentErrs := ExecuteFilterQueries(ctx, runtime, applicable, timeout)
	return append(matched, dependentMatched...), append(errs, dependentErrs...)
}

// dependsOnByCodeID returns, for each dependent filter by code ID, the code
// IDs of the filters it depends on. A filter without an entry is
// unconditional.
func dependsOnByCodeID(dependencies []*policy.FilterDependency) map[string][]string {
	res := make(map[string][]string, len(dependencies))
	for _, d := range dependencies {
		res[d.CodeId] = d.DependsOn
	}
	return res
}

// byDependency splits the filters into the unconditional ones and the ones
// that depend on other filters.
func byDependency(filters []*policy.Mquery, dependsOn map[string][]string) (unconditional, dependent []*policy.Mquery) {
	for _, m := range filters {
		if len(dependsOn[m.CodeId]) == 0 {
			unconditional = append(unconditional, m)
		} else {
			dependent = append(dependent, m)
		}
	}
	return unconditional, dependent
}

// applicableFilters returns the dependent filters for which a filter they
// depend on is among the matched filters.
func applicableFilters(dependent, matched []*policy.Mquery, dependsOn map[string][]string) []*policy.Mquery {
	matchedCodeIDs := make([]string, len(matched))
	for i, m := range matched {
		matchedCodeIDs[i] = m.CodeId
	}

	var res []*policy.Mquery
	for _, m := range dependent {
		if stringx.ContainsAnyOf(matchedCodeIDs, dependsOn[m.CodeId]...) {
			res = append(res, m)
		}
	}
	return res
}
