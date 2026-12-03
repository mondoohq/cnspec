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
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/logger"
	"go.mondoo.com/mql/providers-sdk/v1/upstream"
	"go.mondoo.com/ranger-rpc/codes"
	"go.mondoo.com/ranger-rpc/status"
)

// This file holds the PolicyFiltersV2 path of an asset scan. It is the part of
// runPolicy from the filters on, with the filters coming from
// GetPolicyFiltersV2. runPolicy itself is unchanged apart from the feature
// check that sends a scan here. When GetPolicyFilters is retired, this path
// replaces the one in runPolicy.

// runPolicyV2 gets the asset filters with their dependencies, evaluates only
// the filters that can matter, and then resolves and runs the policy like
// runPolicy.
func (s *localAssetScanner) runPolicyV2(hub policy.PolicyHub, resolver policy.PolicyResolver) (*policy.ResolvedPolicy, error) {
	rawFilters, err := s.policyFiltersV2(hub)
	if err != nil {
		return nil, err
	}

	filters, err := s.updateFiltersV2(rawFilters, 5*time.Second)
	if err != nil {
		return nil, err
	}
	log.Debug().Str("asset", s.job.Asset.Mrn).Msg("client> shell update filters")
	logger.DebugJSON(filters)
	scandump.YAML(s.job.Ctx, "assetFilters", filters)

	// Surface the filters to the datalake so persistent stores (e.g. the
	// SQLite scandb) can record them. Server-side datalakes can no-op.
	if err := s.services.DataLake.SetAssetFilters(s.job.Ctx, s.job.Asset.Mrn, &policy.Mqueries{Items: filters}); err != nil {
		log.Warn().Err(err).Msg("failed to capture asset filters")
	}

	var resolvedPolicy *policy.ResolvedPolicy
	err = s.retryUpstream("ResolveAndUpdateJobs", func() error {
		// A busy platform refuses with ResourceExhausted and a RetryInfo delay;
		// wait that out here. Other errors go to retryUpstream as before.
		return upstream.WithRetry(s.job.Ctx, "ResolveAndUpdateJobs", func() (bool, time.Duration, error) {
			var err error
			resolvedPolicy, err = resolver.ResolveAndUpdateJobs(s.job.Ctx, &policy.UpdateAssetJobsReq{
				AssetMrn:     s.job.Asset.Mrn,
				AssetFilters: filters,
			})
			if status.Code(err) != codes.ResourceExhausted {
				return false, 0, err
			}
			wait, _ := upstream.RetryInfoDelay(err)
			log.Info().Dur("retry_in", wait).Msg("Mondoo Platform is busy, retrying later")
			return true, wait, err
		})
	})
	if err != nil {
		return resolvedPolicy, err
	}
	log.Debug().Str("asset", s.job.Asset.Mrn).Msg("client> got resolved policy bundle for asset")
	scandump.JSON(s.job.Ctx, "resolvedPolicy", resolvedPolicy)

	features := mql.GetFeatures(s.job.Ctx)
	err = executor.ExecuteResolvedPolicy(s.job.Ctx, s.Runtime, resolver, s.job.Asset.Mrn, resolvedPolicy, features, s.ProgressReporter)
	if err != nil {
		return nil, err
	}

	return resolvedPolicy, nil
}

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
