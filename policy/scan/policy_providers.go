// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"maps"
	"slices"

	"github.com/cockroachdb/errors"
	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers"
)

// installProvidersOfResolvedPolicy installs, with their binaries, the
// providers that the asset needs to run its resolved policy. Before the scan
// only schemas were installed (Bundle.EnsureRequirementSchemas): the bundle
// of a space requires many providers, and most of its policies do not apply
// to this asset.
//
// The resolved policy says which providers these are: each of its execution
// queries names the providers that its code reads. That list is for this
// asset, after the filters and the variants. A resolved policy from a service
// that does not name them gives the providers that the policies of the asset
// require (providersOfAppliedPolicies).
//
// It does nothing without an upstream, and without auto-update.
func (s *localAssetScanner) installProvidersOfResolvedPolicy(resolved *policy.ResolvedPolicy) error {
	if s.services.Upstream == nil {
		return nil
	}

	names := s.providersToInstall(resolved)
	log.Debug().Str("asset", s.job.Asset.GetMrn()).Strs("providers", names).
		Msg("providers that the resolved policy of the asset needs")
	if err := policy.EnsureProviderBinaries(names, s.autoUpdate); err != nil {
		return errors.Wrap(err, "failed to install the providers of the resolved policy of the asset")
	}
	return nil
}

// providersToInstall returns the providers that the asset needs with their
// binary: the ones its execution queries read, or, when the resolved policy
// does not name them, the ones its policies require.
func (s *localAssetScanner) providersToInstall(resolved *policy.ResolvedPolicy) []string {
	names, known := providersOfExecutionQueries(resolved)
	if !known {
		return s.providersOfAppliedPolicies(resolved)
	}
	return withoutProviders(names, providers.GetBuiltinProviderNames())
}

// providersOfExecutionQueries returns the names of the providers that the
// execution queries of a resolved policy read, sorted and once each.
//
// It reports false when no execution query names a provider: the providers
// are then not known. One resolve builds a resolved policy, so its queries
// all have their providers or none has. A resolved policy whose queries all
// read no resource is also "not known". That only costs the caller the
// `require` lists, which is what a scan used before.
func providersOfExecutionQueries(resolved *policy.ResolvedPolicy) ([]string, bool) {
	names := map[string]struct{}{}
	for _, query := range resolved.GetExecutionJob().GetQueries() {
		for _, name := range query.GetProviders() {
			names[name] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(names)), len(names) != 0
}

// withoutProviders returns the names that are not in the other list. A scan
// uses it to leave out the providers that this binary has built in: they are
// there without an installation, and mql says which ones they are.
func withoutProviders(names []string, other []string) []string {
	res := []string{}
	for _, name := range names {
		if !slices.Contains(other, name) {
			res = append(res, name)
		}
	}
	return res
}

// providersOfAppliedPolicies returns the providers that the policies and
// query packs of the resolved policy require. It needs the bundle of the
// space, which has the `require` lists.
func (s *localAssetScanner) providersOfAppliedPolicies(resolved *policy.ResolvedPolicy) []string {
	if s.job.Bundle == nil {
		return nil
	}
	return s.job.Bundle.RequiredProviders(appliedPolicies(resolved))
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
