// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"errors"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/internal/scandump"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/executor"
	"go.mondoo.com/mql/logger"
)

// This file holds the PolicyFiltersV2 steps of an asset scan. runPolicy uses
// them in place of GetPolicyFilters and UpdateFilters when the feature is on.

// policyFiltersV2 gets the asset filters of the asset together with the
// dependencies between them.
func (s *localAssetScanner) policyFiltersV2(hub policy.PolicyHub) (executor.AssetFilters, error) {
	var rawFilters *policy.GetPolicyFiltersV2Resp
	err := s.retryUpstream("GetPolicyFiltersV2", func() error {
		var err error
		rawFilters, err = hub.GetPolicyFiltersV2(s.job.Ctx, &policy.GetPolicyFiltersV2Req{Mrn: s.job.Asset.Mrn})
		return err
	})
	if err != nil {
		return executor.AssetFilters{}, err
	}
	log.Debug().Str("asset", s.job.Asset.Mrn).Int("dependencies", len(rawFilters.Dependencies)).
		Msg("client> got policy filters with dependencies")
	logger.TraceJSON(rawFilters)
	scandump.YAML(s.job.Ctx, "policyFilters", rawFilters)

	dependsOn := make(map[string][]string, len(rawFilters.Dependencies))
	for _, d := range rawFilters.Dependencies {
		dependsOn[d.CodeId] = d.DependsOn
	}
	return executor.AssetFilters{Filters: rawFilters.Filters, DependsOn: dependsOn}, nil
}

// updateFiltersV2 runs the filters against the backend and returns the
// matching ones, like UpdateFilters. It skips a dependent filter when no
// filter it depends on matched.
func (s *localAssetScanner) updateFiltersV2(filters executor.AssetFilters, timeout time.Duration) ([]*policy.Mquery, error) {
	queries, errs := executor.ExecuteFilterQueriesWithDependencies(s.job.Ctx, s.Runtime, filters, timeout)

	return queries, multipleErrors(errs)
}

// multipleErrors returns the given errors as one error, with the same text as
// the error of UpdateFilters. It returns nil when there are no errors.
func multipleErrors(errs []error) error {
	if len(errs) == 0 {
		return nil
	}
	w := strings.Builder{}
	for i := range errs {
		w.WriteString(errs[i].Error() + "\n")
	}
	return errors.New("received multiple errors: " + w.String())
}
