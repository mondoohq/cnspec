// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/cockroachdb/errors"
	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/upstream"
)

// A scan that reports to a platform gets the bundle of its space, and it
// installs every provider that this bundle requires before it looks at an
// asset (Bundle.EnsureRequirements). Most of those providers do not apply to
// the scanned assets.
//
// With the PolicyFiltersV2 feature the scan does not do that. A service names
// the providers that compiled MQL reads, and each asset installs the ones
// that the service names for it, in two places:
//
//	before a level of filters runs -> the providers of the filters of that level
//	after the resolve              -> the providers of the execution queries
//
// The filters run level by level (executor.ExecuteFilterQueriesByLevel): the
// group filters first, and a filter under another one, such as the filter of
// a check or query, only when a filter above it matched. So the provider of
// such a filter is installed only when the filter has to run.
//
// A service that names no providers in one of the two places gets the install
// of every required provider in that place, once for the scan job. Each place
// decides for itself: a service can name the providers of the filters, which
// it compiles for the request, and still send a resolved policy that it
// stored before it named any.
//
// Without the feature a scan installs every required provider before it
// starts, as it always did, and nothing here runs.

// hasRequirementsOfUpstream reports if the job has a bundle from the server
// with provider requirements. A local bundle has its requirements ensured
// before it is compiled, in loadPolicies().
func hasRequirementsOfUpstream(job *Job, upstream *upstream.UpstreamConfig) bool {
	return job.Bundle != nil && upstream != nil && upstream.Creds != nil && job.Bundle.HasRequirements()
}

// installsRequirementsBeforeScan reports if the scan installs every required
// provider before it looks at an asset. With the PolicyFiltersV2 feature each
// asset installs what the service names for it.
func installsRequirementsBeforeScan(ctx context.Context, job *Job, upstream *upstream.UpstreamConfig) bool {
	return hasRequirementsOfUpstream(job, upstream) && !mql.GetFeatures(ctx).IsActive(mql.PolicyFiltersV2)
}

// filterLevelRun runs the filters of one level for an asset: the group
// filters, or the filters under a matched filter. It installs the providers
// of the level first. So the provider that only the filter of a check reads
// is not installed when the group of that check does not apply to the asset.
type filterLevelRun struct {
	scanner *localAssetScanner
	timeout time.Duration
	// namesProviders says if the service names the providers of its filters.
	// It is for the whole response and not for one level: a level can have
	// only filters that read no resource.
	namesProviders bool
}

func (r filterLevelRun) execute(level []*policy.Mquery) ([]*policy.Mquery, []error) {
	if err := r.installProviders(level); err != nil {
		return nil, []error{err}
	}
	return r.scanner.FilterQueries(level, r.timeout)
}

// installProviders installs the providers that the filters of the level
// read, before they run: a filter compiles only with the resources of the
// provider it reads.
func (r filterLevelRun) installProviders(level []*policy.Mquery) error {
	const failed = "failed to install the providers of the asset filters"
	if !r.namesProviders {
		return errors.Wrap(r.scanner.installRequirements(), failed)
	}
	return errors.Wrap(r.scanner.installNamedProviders(providersOfFilters(level)), failed)
}

// installProvidersOfExecutionQueries installs the providers that the asset
// needs to run its resolved policy, after the resolve. The list is for this
// asset, after the filters and the variants. It does nothing without the
// PolicyFiltersV2 feature.
func (s *localAssetScanner) installProvidersOfExecutionQueries(resolved *policy.ResolvedPolicy) error {
	if !mql.GetFeatures(s.job.Ctx).IsActive(mql.PolicyFiltersV2) {
		return nil
	}

	const failed = "failed to install the providers of the execution queries of the asset"
	named := providersOfExecutionQueries(resolved)
	if !namesProviders(named) {
		return errors.Wrap(s.installRequirements(), failed)
	}
	return errors.Wrap(s.installNamedProviders(named), failed)
}

// installRequirements installs every provider that the bundle of the job
// requires, once for the job. It is for a service that names no providers.
func (s *localAssetScanner) installRequirements() error {
	log.Debug().Str("asset", s.job.Asset.GetMrn()).
		Msg("the service names no providers, the scan uses the requirements of the bundle")
	return s.job.requirements.ensure()
}

// installNamedProviders installs the named providers that this binary does
// not have built in. Without auto-update it installs nothing.
func (s *localAssetScanner) installNamedProviders(named [][]string) error {
	names := providersToInstall(named, providers.GetBuiltinProviderNames())
	log.Debug().Str("asset", s.job.Asset.GetMrn()).Strs("providers", names).
		Msg("providers that the service names for the asset")
	return policy.EnsureProviders(names, s.autoUpdate)
}

// providersOfFilters returns the providers that each asset filter names.
func providersOfFilters(filters []*policy.Mquery) [][]string {
	res := make([][]string, 0, len(filters))
	for _, filter := range filters {
		res = append(res, filter.GetProviders())
	}
	return res
}

// providersOfExecutionQueries returns the providers that each execution query
// of a resolved policy names.
func providersOfExecutionQueries(resolved *policy.ResolvedPolicy) [][]string {
	queries := resolved.GetExecutionJob().GetQueries()
	res := make([][]string, 0, len(queries))
	for _, query := range queries {
		res = append(res, query.GetProviders())
	}
	return res
}

// namesProviders reports if the service names providers: one of the items
// has a provider. One response comes from one version of a service, so its
// items all have their providers or none has.
//
// What this cannot tell: an item whose MQL the service could not compile has
// no providers, as an item that reads no resource. Next to items that name
// providers, the provider of such an item is not installed.
func namesProviders(named [][]string) bool {
	for _, names := range named {
		if len(names) > 0 {
			return true
		}
	}
	return false
}

// providersToInstall returns the named providers without the ones that this
// binary has built in, sorted and once each. The built-in ones are there
// without an installation, and mql says which ones they are.
func providersToInstall(named [][]string, builtIn []string) []string {
	install := map[string]struct{}{}
	for _, names := range named {
		for _, name := range names {
			if !slices.Contains(builtIn, name) {
				install[name] = struct{}{}
			}
		}
	}
	return slices.Sorted(maps.Keys(install))
}

// jobRequirements installs every provider that the bundle of a scan job
// requires, once for the job. It is what a scan with the PolicyFiltersV2
// feature does when the service names no providers. The assets of a job run
// at the same time and share it.
type jobRequirements struct {
	// install installs the required providers (Bundle.EnsureRequirements).
	install    func(autoUpdate bool) error
	autoUpdate bool

	mu sync.Mutex
	// done says that the required providers were installed for this job.
	done bool
}

// newJobRequirements is for the bundle of the job. A job without a bundle
// from the server has nothing to install here.
func newJobRequirements(job *Job, upstream *upstream.UpstreamConfig, autoUpdate bool) *jobRequirements {
	res := &jobRequirements{install: noRequirements, autoUpdate: autoUpdate}
	if hasRequirementsOfUpstream(job, upstream) {
		res.install = job.Bundle.EnsureRequirements
	}
	return res
}

func noRequirements(bool) error {
	return nil
}

// ensure installs the required providers when no asset of the job did it
// before. After an error the next asset tries again.
func (r *jobRequirements) ensure() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.done {
		return nil
	}
	if err := r.install(r.autoUpdate); err != nil {
		return errors.Wrap(err, "failed to ensure policy requirements")
	}
	r.done = true
	return nil
}
