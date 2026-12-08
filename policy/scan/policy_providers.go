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

// A scan that reports to a platform installs every provider that the bundle
// of its space requires, before it looks at an asset. Most of those providers
// do not apply to the scanned assets.
//
// This file has the other way, and all of it:
//
//	the PolicyFiltersV2 feature is on, and the service names the providers
//	that its filters and its execution queries read
//	    -> each asset installs the named providers
//	in every other case
//	    -> the scan installs the providers that the bundle requires, as before
//
// An asset installs the named providers in two places:
//
//	before a level of filters runs -> the providers of the filters of that level
//	after the resolve              -> the providers of the execution queries
//
// The filters run level by level (executor.ExecuteFilterQueriesByLevel), so
// the provider of a filter under a group filter is installed only when that
// group filter matched.

// hasRequirementsOfUpstream reports if the job has a bundle from the server
// with provider requirements. A local bundle has its requirements ensured
// before it is compiled, in loadPolicies().
func hasRequirementsOfUpstream(job *Job, upstream *upstream.UpstreamConfig) bool {
	return job.Bundle != nil && upstream != nil && upstream.Creds != nil && job.Bundle.HasRequirements()
}

// installsRequirementsBeforeScan reports if the scan installs every required
// provider before it looks at an asset. With the PolicyFiltersV2 feature each
// asset decides what to install.
func installsRequirementsBeforeScan(ctx context.Context, job *Job, upstream *upstream.UpstreamConfig) bool {
	return hasRequirementsOfUpstream(job, upstream) && !mql.GetFeatures(ctx).IsActive(mql.PolicyFiltersV2)
}

// filterLevelRun runs the filters of one level for an asset: the group
// filters, or the filters under a matched filter. It installs the providers
// of the level first.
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
		return errors.Wrap(r.scanner.job.providers.ensureRequirements(), failed)
	}
	return errors.Wrap(r.scanner.job.providers.ensureNamed(providersOfFilters(level)), failed)
}

// installProvidersOfExecutionQueries installs the providers that the asset
// needs to run its resolved policy, after the resolve. It does nothing
// without the PolicyFiltersV2 feature.
func (s *localAssetScanner) installProvidersOfExecutionQueries(resolved *policy.ResolvedPolicy) error {
	if !mql.GetFeatures(s.job.Ctx).IsActive(mql.PolicyFiltersV2) {
		return nil
	}

	const failed = "failed to install the providers of the execution queries of the asset"
	named := providersOfExecutionQueries(resolved)
	if !namesProviders(named) {
		return errors.Wrap(s.job.providers.ensureRequirements(), failed)
	}
	return errors.Wrap(s.job.providers.ensureNamed(named), failed)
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
func namesProviders(named [][]string) bool {
	for _, names := range named {
		if len(names) > 0 {
			return true
		}
	}
	return false
}

// providersToInstall returns the named providers without the ones that this
// binary has built in, sorted and once each.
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

// jobProviders installs providers for a scan job with the PolicyFiltersV2
// feature. The assets of a job run at the same time and share it, so a
// provider is asked for once for the job, and not once for each asset.
type jobProviders struct {
	// installRequirements installs every provider that the bundle of the job
	// requires (Bundle.EnsureRequirements).
	installRequirements func(autoUpdate bool) error
	// ensureProvider installs one provider that is not there
	// (providers.EnsureProvider of mql).
	ensureProvider func(providers.ProviderLookup, bool, providers.Providers) (*providers.Provider, error)
	autoUpdate     bool

	mu sync.Mutex
	// requirementsDone says that the required providers were installed.
	requirementsDone bool
	// namedDone has the named providers that an asset asked for before.
	namedDone map[string]bool
}

// newJobProviders is for the bundle of the job. A job without a bundle from
// the server has no requirements, so they count as installed.
func newJobProviders(job *Job, upstream *upstream.UpstreamConfig, autoUpdate bool) *jobProviders {
	res := &jobProviders{
		ensureProvider: providers.EnsureProvider,
		autoUpdate:     autoUpdate,
		namedDone:      map[string]bool{},
	}
	if hasRequirementsOfUpstream(job, upstream) {
		res.installRequirements = job.Bundle.EnsureRequirements
	} else {
		res.requirementsDone = true
	}
	return res
}

// ensureRequirements installs the providers that the bundle requires, when
// no asset of the job did it before. It is what a scan does without the
// feature, and it is for a service that names no providers. After an error
// the next asset tries again.
func (p *jobProviders) ensureRequirements() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.requirementsDone {
		return nil
	}
	if err := p.installRequirements(p.autoUpdate); err != nil {
		return errors.Wrap(err, "failed to ensure policy requirements")
	}
	p.requirementsDone = true
	return nil
}

// ensureNamed installs the named providers that this binary does not have
// built in and that no asset of the job asked for before. After an error the
// next asset tries again.
//
// Without auto-update nothing is installed. A provider that is not there is
// reported, as for a requirement of a bundle.
func (p *jobProviders) ensureNamed(named [][]string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	for _, name := range providersToInstall(named, providers.GetBuiltinProviderNames()) {
		if p.namedDone[name] {
			continue
		}
		if _, err := p.ensureProvider(providers.ProviderLookup{ProviderName: name}, p.autoUpdate, nil); err != nil {
			if p.autoUpdate {
				return errors.Wrap(err, "failed to install provider '"+name+"'")
			}
			log.Warn().Str("provider", name).Msg("provider is not installed, the asset reads it")
		}
		p.namedDone[name] = true
	}
	return nil
}
