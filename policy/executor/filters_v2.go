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

// NewAssetFilters returns the asset filters of a GetPolicyFiltersV2 response.
func NewAssetFilters(resp *policy.GetPolicyFiltersV2Resp) AssetFilters {
	dependsOn := make(map[string][]string, len(resp.GetDependencies()))
	for _, d := range resp.GetDependencies() {
		dependsOn[d.CodeId] = d.DependsOn
	}
	return AssetFilters{Filters: resp.GetFilters(), DependsOn: dependsOn}
}

// ExecuteFilterQueriesWithDependencies runs the asset filters and returns the
// ones that match.
//
// The unconditional filters run first. A dependent filter runs only when a
// filter it depends on matched.
//
// The resolver matches a group only by a filter the client sends back as
// matched. A group filter that did not match, for any reason (it is false, it
// did not compile, it ended in an error, or it is not in the list), cannot
// make its group match, so the filters of its checks and queries have no
// effect.
//
// The caller must ask for the resolution with the V2 filter rules
// (UpdateAssetJobsReq.PolicyFiltersV2). With the V1 rules, a filter that is
// skipped here can decide if the resolver looks at a policy.
func ExecuteFilterQueriesWithDependencies(ctx context.Context, runtime llx.Runtime, filters AssetFilters, timeout time.Duration) ([]*policy.Mquery, []error) {
	unconditional, dependent := filters.byDependency()
	matched, errs := ExecuteFilterQueries(ctx, runtime, unconditional, timeout)

	applicable := filters.applicable(dependent, matched)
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

// byDependency splits the filters into the unconditional ones and the ones
// that depend on other filters.
func (f AssetFilters) byDependency() (unconditional, dependent []*policy.Mquery) {
	for _, m := range f.Filters {
		if len(f.DependsOn[m.CodeId]) == 0 {
			unconditional = append(unconditional, m)
		} else {
			dependent = append(dependent, m)
		}
	}
	return unconditional, dependent
}

// applicable returns the dependent filters for which a filter they depend on
// is among the matched filters.
func (f AssetFilters) applicable(dependent, matched []*policy.Mquery) []*policy.Mquery {
	matchedCodeIDs := make([]string, len(matched))
	for i, m := range matched {
		matchedCodeIDs[i] = m.CodeId
	}

	var res []*policy.Mquery
	for _, m := range dependent {
		if stringx.ContainsAnyOf(matchedCodeIDs, f.DependsOn[m.CodeId]...) {
			res = append(res, m)
		}
	}
	return res
}
