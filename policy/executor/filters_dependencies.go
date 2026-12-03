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

// AssetFilters are the asset filters of a scan, with the dependencies between
// them.
type AssetFilters struct {
	Filters []*policy.Mquery
	// DependsOn names, for a dependent filter by code ID, the code IDs of the
	// filters it depends on: the filter of a check or query depends on the
	// filters of its group (see policy.Bundle.AssetFilterDependencies). A
	// filter without an entry is unconditional.
	DependsOn map[string][]string
}

// ExecuteFilterQueriesWithDependencies runs the asset filters and returns the
// ones that match.
//
// The unconditional filters run first. A dependent filter runs only when a
// filter it depends on matched.
//
// That rule is exact, not a guess. The resolver matches a group only by a
// filter the client sends back as matched. A group filter that did not match,
// for any reason (it is false, it did not compile, it ended in an error, or it
// is not in the list), cannot make its group match, so the filters of the
// group's checks and queries cannot matter.
func ExecuteFilterQueriesWithDependencies(ctx context.Context, runtime llx.Runtime, filters AssetFilters, timeout time.Duration) ([]*policy.Mquery, []error) {
	var unconditional, dependent []*policy.Mquery
	for _, m := range filters.Filters {
		if len(filters.DependsOn[m.CodeId]) == 0 {
			unconditional = append(unconditional, m)
		} else {
			dependent = append(dependent, m)
		}
	}

	matched, errs := ExecuteFilterQueries(ctx, runtime, unconditional, timeout)
	if len(dependent) == 0 {
		return matched, errs
	}

	matchedCodeIDs := make([]string, len(matched))
	for i, m := range matched {
		matchedCodeIDs[i] = m.CodeId
	}

	var applicable []*policy.Mquery
	for _, m := range dependent {
		if stringx.ContainsAnyOf(matchedCodeIDs, filters.DependsOn[m.CodeId]...) {
			applicable = append(applicable, m)
		}
	}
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
