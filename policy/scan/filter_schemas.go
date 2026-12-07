// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"maps"
	"slices"
	"sync"

	"github.com/cockroachdb/errors"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/executor"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/providers-sdk/v1/upstream"
)

// A scan with the PolicyFiltersV2 feature does not install the schema of
// every provider that the bundle of the space requires before it starts. The
// GetPolicyFiltersV2 response names the providers that each filter reads, and
// the scan installs a schema when a level of filters is about to run
// (executor.ExecuteFilterQueriesByLevel):
//
//	the service knows the providers of every filter of the level
//	    -> the schemas of those providers
//	a filter of the level has no entry, or the response has no providers
//	    -> the schema of every required provider, as a scan without the feature
//
// The binaries are not installed here. A filter that starts a provider
// completes its installation, and the scan installs the providers of the
// policies that apply to the asset after the resolve
// (installProvidersOfAppliedPolicies).

// hasRequirementsOfUpstream reports if the job has a bundle from the server
// with provider requirements. Local policy bundles have their requirements
// ensured before compilation in loadPolicies().
func hasRequirementsOfUpstream(job *Job, upstream *upstream.UpstreamConfig) bool {
	return job.Bundle != nil && upstream != nil && upstream.Creds != nil && job.Bundle.HasRequirements()
}

// installsSchemasBeforeScan reports if the scan installs the schema of every
// required provider before it looks at an asset. A scan with the
// PolicyFiltersV2 feature installs them for the filters it runs.
func installsSchemasBeforeScan(ctx context.Context, job *Job, upstream *upstream.UpstreamConfig) bool {
	return hasRequirementsOfUpstream(job, upstream) && !mql.GetFeatures(ctx).IsActive(mql.PolicyFiltersV2)
}

// filterSchemaInstalls installs provider schemas for the asset filters of
// one scan job. The assets of the job share it, so each provider is handled
// once for the job: installed, or reported as missing without auto-update.
type filterSchemaInstalls struct {
	// bundle has the requirements for the case that the providers of a
	// filter are not known. It is nil when the job has no bundle from the
	// server: there is nothing to install then.
	bundle     *policy.Bundle
	autoUpdate bool

	mu sync.Mutex
	// done has the providers that were handled for this job.
	done map[string]struct{}
	// requirementsDone says that the schema of every required provider was
	// handled for this job.
	requirementsDone bool
}

func newFilterSchemaInstalls(job *Job, upstream *upstream.UpstreamConfig, autoUpdate bool) *filterSchemaInstalls {
	res := &filterSchemaInstalls{autoUpdate: autoUpdate, done: map[string]struct{}{}}
	if hasRequirementsOfUpstream(job, upstream) {
		res.bundle = job.Bundle
	}
	return res
}

// ensureProviders makes the schemas of the named providers available.
func (i *filterSchemaInstalls) ensureProviders(names []string) error {
	i.mu.Lock()
	defer i.mu.Unlock()

	todo := i.notDone(names)
	if err := policy.EnsureProviderSchemas(todo, i.autoUpdate); err != nil {
		return errors.Wrap(err, "failed to install the providers of the asset filters")
	}
	for _, name := range todo {
		i.done[name] = struct{}{}
	}
	return nil
}

// notDone returns the named providers that were not handled for this job.
func (i *filterSchemaInstalls) notDone(names []string) []string {
	var res []string
	for _, name := range names {
		if _, ok := i.done[name]; !ok {
			res = append(res, name)
		}
	}
	return res
}

// ensureRequirements makes the schema of every provider available that the
// bundle of the job requires.
func (i *filterSchemaInstalls) ensureRequirements() error {
	i.mu.Lock()
	defer i.mu.Unlock()

	if i.requirementsDone || i.bundle == nil {
		return nil
	}
	if err := i.bundle.EnsureRequirementSchemas(i.autoUpdate); err != nil {
		return errors.Wrap(err, "failed to ensure policy requirements")
	}
	i.requirementsDone = true
	return nil
}

// assetFilterSchemas makes the schemas available for the filters of one
// asset. It is the executor.FilterSchemas of that asset.
type assetFilterSchemas struct {
	installs *filterSchemaInstalls
	// providers has the providers of each filter by code ID. A filter
	// without an entry is not known.
	providers map[string]*policy.QueryProviders
}

var _ executor.FilterSchemas = assetFilterSchemas{}

// newAssetFilterSchemas takes the providers of the filters from the response.
// A response without providers knows no filter.
func newAssetFilterSchemas(installs *filterSchemaInstalls, filters *policy.GetPolicyFiltersV2Resp) assetFilterSchemas {
	return assetFilterSchemas{installs: installs, providers: filters.GetProviders()}
}

func (s assetFilterSchemas) EnsureSchemasOfFilters(filters []*policy.Mquery) error {
	names, known := s.providersOf(filters)
	if !known {
		return s.installs.ensureRequirements()
	}
	return s.installs.ensureProviders(names)
}

// providersOf returns the providers that the given filters read, sorted. It
// reports false when one of the filters is not known: then the providers of
// the level are not known.
func (s assetFilterSchemas) providersOf(filters []*policy.Mquery) ([]string, bool) {
	names := map[string]struct{}{}
	for _, m := range filters {
		entry, known := s.providers[m.CodeId]
		if !known {
			return nil, false
		}
		for _, name := range entry.GetProviders() {
			names[name] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(names)), true
}
