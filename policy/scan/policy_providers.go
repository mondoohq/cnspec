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
	if !r.namesProviders {
		return errors.Wrap(r.scanner.job.providers.ensureRequirements(), "failed to install the providers of the asset filters")
	}
	r.scanner.job.providers.ensureNamed(providersOfFilters(level))
	return nil
}

// installProvidersOfExecutionQueries installs the providers that the asset
// needs to run its resolved policy, after the resolve. It does nothing
// without the PolicyFiltersV2 feature.
func (s *localAssetScanner) installProvidersOfExecutionQueries(resolved *policy.ResolvedPolicy) error {
	if !mql.GetFeatures(s.job.Ctx).IsActive(mql.PolicyFiltersV2) {
		return nil
	}

	names := providersOfExecutionQueries(resolved)
	if len(names) == 0 {
		return errors.Wrap(s.job.providers.ensureRequirements(), "failed to install the providers of the execution queries of the asset")
	}
	s.job.providers.ensureNamed(names)
	return nil
}

// providersOfFilters returns the providers that the asset filters name. It
// is empty when the service names no providers.
//
// One response comes from one version of a service, so one named provider is
// enough to know that the service names them. A filter that the service
// could not compile has none, next to filters that have them: its provider
// is not installed, and it does not compile on the client either.
func providersOfFilters(filters []*policy.Mquery) []string {
	var res []string
	for _, filter := range filters {
		res = append(res, filter.GetProviders()...)
	}
	return res
}

// providersOfExecutionQueries returns the providers that the execution
// queries of a resolved policy name. It is empty when the service names no
// providers.
func providersOfExecutionQueries(resolved *policy.ResolvedPolicy) []string {
	var res []string
	for _, query := range resolved.GetExecutionJob().GetQueries() {
		res = append(res, query.GetProviders()...)
	}
	return res
}

// providersToInstall returns the named providers without the ones that this
// binary has built in, sorted and once each.
func providersToInstall(names []string, builtIn []string) []string {
	install := map[string]struct{}{}
	for _, name := range names {
		if !slices.Contains(builtIn, name) {
			install[name] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(install))
}

// providerInstaller is how a scan job installs providers.
type providerInstaller interface {
	// installRequirements installs every provider that the bundle of the job
	// requires.
	installRequirements(autoUpdate bool) error
	// installProvider installs the provider with the given name when it is
	// not there.
	installProvider(name string, autoUpdate bool) error
}

// mqlProviderInstaller installs with the functions that a scan without the
// feature uses: Bundle.EnsureRequirements, and providers.EnsureProvider of
// mql, which EnsureRequirements calls for each required provider.
type mqlProviderInstaller struct {
	// bundle is the bundle of the job from the server.
	bundle *policy.Bundle
}

func (i mqlProviderInstaller) installRequirements(autoUpdate bool) error {
	return i.bundle.EnsureRequirements(autoUpdate)
}

func (i mqlProviderInstaller) installProvider(name string, autoUpdate bool) error {
	_, err := providers.EnsureProvider(providers.ProviderLookup{ProviderName: name}, autoUpdate, nil)
	return err
}

// jobProviders installs providers for a scan job with the PolicyFiltersV2
// feature. The assets of a job run at the same time and share it, so a
// provider is asked for once for the job, and not once for each asset.
type jobProviders struct {
	installer  providerInstaller
	autoUpdate bool

	mu sync.Mutex
	// requirementsDone says that the required providers were installed.
	requirementsDone bool
	// namedDone has the named providers that an asset asked for before.
	namedDone map[string]bool
}

// newJobProviders is for the bundle of the job. A job without a bundle from
// the server has no requirements, so they count as installed.
func newJobProviders(job *Job, upstream *upstream.UpstreamConfig, autoUpdate bool) *jobProviders {
	return &jobProviders{
		installer:        mqlProviderInstaller{bundle: job.Bundle},
		autoUpdate:       autoUpdate,
		requirementsDone: !hasRequirementsOfUpstream(job, upstream),
		namedDone:        map[string]bool{},
	}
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
	if err := p.installer.installRequirements(p.autoUpdate); err != nil {
		return errors.Wrap(err, "failed to ensure policy requirements")
	}
	p.requirementsDone = true
	return nil
}

// ensureNamed installs each named provider that this binary does not have
// built in and that no asset of the job asked for before.
//
// A provider that cannot be installed does not stop the scan: there is no
// registry on the network, auto-update is off, or there is no build for the
// platform. The scan reports it once for the job and goes on with the
// providers it has. A filter of that provider then does not compile and does
// not match, and a query of it fails, as in a scan without the feature when
// the provider is not there.
func (p *jobProviders) ensureNamed(names []string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	for _, name := range providersToInstall(names, providers.GetBuiltinProviderNames()) {
		if p.namedDone[name] {
			continue
		}
		p.namedDone[name] = true
		if err := p.installer.installProvider(name, p.autoUpdate); err != nil {
			log.Warn().Err(err).Str("provider", name).Msg("provider is not installed, the asset reads it")
		}
	}
}
