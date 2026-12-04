// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"github.com/cockroachdb/errors"
	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/policy"
)

// installProvidersOfAppliedPolicies installs, with their binaries, the
// providers that the policies of the resolved policy require. Before the scan
// only their schemas were installed (Bundle.EnsureRequirementSchemas): the
// bundle of a space requires many providers, and most of its policies do not
// apply to this asset.
//
// It does nothing for an upstream that the scan resolves against without the
// bundle of the space, and without auto-update.
func (s *localAssetScanner) installProvidersOfAppliedPolicies(resolved *policy.ResolvedPolicy) error {
	if s.job.Bundle == nil || s.services.Upstream == nil {
		return nil
	}

	names := s.job.Bundle.RequiredProviders(appliedPolicies(resolved))
	log.Debug().Str("asset", s.job.Asset.Mrn).Strs("providers", names).
		Msg("providers that the policies of the asset require")
	if err := policy.EnsureProviderBinaries(names, s.autoUpdate); err != nil {
		return errors.Wrap(err, "failed to install the providers of the policies that apply to the asset")
	}
	return nil
}

// appliedPolicies returns what the reporting jobs of a resolved policy report
// on: the MRNs of the policies and query packs that apply to the asset, next
// to those of their checks and queries.
func appliedPolicies(resolved *policy.ResolvedPolicy) map[string]struct{} {
	res := map[string]struct{}{}
	for _, job := range resolved.GetCollectorJob().GetReportingJobs() {
		res[job.QrId] = struct{}{}
	}
	return res
}
