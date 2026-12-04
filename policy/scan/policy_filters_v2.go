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

// matchingFiltersV2 is the PolicyFiltersV2 step of an asset scan. runPolicy
// uses it in place of GetPolicyFilters and UpdateFilters when the feature is
// on. It gets the asset filters of the asset together with the dependencies
// between them, runs them against the backend and returns the matching ones.
// It skips a dependent filter when no filter it depends on matched.
func (s *localAssetScanner) matchingFiltersV2(hub policy.PolicyHub, timeout time.Duration) ([]*policy.Mquery, error) {
	var rawFilters *policy.GetPolicyFiltersV2Resp
	err := s.retryUpstream("GetPolicyFiltersV2", func() error {
		var err error
		rawFilters, err = hub.GetPolicyFiltersV2(s.job.Ctx, &policy.GetPolicyFiltersV2Req{Mrn: s.job.Asset.Mrn})
		return err
	})
	if err != nil {
		return nil, err
	}
	log.Debug().Str("asset", s.job.Asset.Mrn).Int("dependencies", len(rawFilters.Dependencies)).
		Msg("client> got policy filters with dependencies")
	logger.TraceJSON(rawFilters)
	scandump.YAML(s.job.Ctx, "policyFilters", rawFilters)

	dependsOn := make(map[string][]string, len(rawFilters.Dependencies))
	for _, d := range rawFilters.Dependencies {
		dependsOn[d.CodeId] = d.DependsOn
	}
	filters := executor.AssetFilters{Filters: rawFilters.Filters, DependsOn: dependsOn}

	matching, errs := executor.ExecuteFilterQueriesWithDependencies(s.job.Ctx, s.Runtime, filters, timeout)
	return matching, multipleErrors(errs)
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
