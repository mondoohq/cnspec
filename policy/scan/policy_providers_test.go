// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/upstream"
)

// recordedInstalls stands in for the installs of a scan job. It records the
// auto-update value of each install of the requirements, and the name of each
// provider that the job asked mql for.
type recordedInstalls struct {
	requirements []bool
	named        []string
	err          error
}

func (r *recordedInstalls) installRequirements(autoUpdate bool) error {
	r.requirements = append(r.requirements, autoUpdate)
	return r.err
}

// ensureProvider has the signature of providers.EnsureProvider of mql.
func (r *recordedInstalls) ensureProvider(search providers.ProviderLookup, _ bool, _ providers.Providers) (*providers.Provider, error) {
	r.named = append(r.named, search.ProviderName)
	return nil, r.err
}

// forJob returns the providers of a job that install into the record.
func (r *recordedInstalls) forJob(autoUpdate bool) *jobProviders {
	return &jobProviders{
		installRequirements: r.installRequirements,
		ensureProvider:      r.ensureProvider,
		autoUpdate:          autoUpdate,
		namedDone:           map[string]bool{},
	}
}

func TestProvidersToInstall(t *testing.T) {
	builtIn := []string{"core"}

	t.Run("the named providers, sorted and once each, without the built-in ones", func(t *testing.T) {
		names := providersToInstall([][]string{
			{"os"},
			{"core", "os"},
			{"network"},
			{"aws", "core"},
			nil,
		}, builtIn)

		assert.Equal(t, []string{"aws", "network", "os"}, names)
	})

	t.Run("nothing to install when every named provider is built in", func(t *testing.T) {
		assert.Empty(t, providersToInstall([][]string{{"core"}, nil}, builtIn))
	})

	t.Run("nothing to install without named providers", func(t *testing.T) {
		assert.Empty(t, providersToInstall([][]string{nil, {}}, builtIn))
		assert.Empty(t, providersToInstall(nil, builtIn))
	})
}

func TestNamesProviders(t *testing.T) {
	t.Run("one item with a provider is enough", func(t *testing.T) {
		assert.True(t, namesProviders([][]string{nil, {"os"}, {}}))
	})

	t.Run("a built-in provider counts: the service named it", func(t *testing.T) {
		assert.True(t, namesProviders([][]string{{"core"}}))
	})

	t.Run("no item names a provider", func(t *testing.T) {
		assert.False(t, namesProviders([][]string{nil, {}}))
	})

	t.Run("no items", func(t *testing.T) {
		assert.False(t, namesProviders(nil))
	})
}

func TestProvidersOfFilters(t *testing.T) {
	filters := []*policy.Mquery{
		{Mql: `asset.family.contains("unix")`, Providers: []string{"core"}},
		{Mql: `asset.platform == "terraform-plan" && terraform.plan.resourceChanges != empty`, Providers: []string{"core", "terraform"}},
		{Mql: `1 == 1`},
	}

	assert.Equal(t, [][]string{{"core"}, {"core", "terraform"}, nil}, providersOfFilters(filters))
	assert.Empty(t, providersOfFilters(nil))
}

func TestProvidersOfExecutionQueries(t *testing.T) {
	resolved := &policy.ResolvedPolicy{ExecutionJob: &policy.ExecutionJob{Queries: map[string]*policy.ExecutionQuery{
		"asset-has-purl": {Providers: []string{"core", "os"}},
	}}}

	assert.Equal(t, [][]string{{"core", "os"}}, providersOfExecutionQueries(resolved))
	assert.Empty(t, providersOfExecutionQueries(&policy.ResolvedPolicy{}))
}

// core is built in, so it is never installed.
func TestInstallProvidersOfFiltersAndExecutionQueries(t *testing.T) {
	asset := &inventory.Asset{Mrn: "asset1"}
	withFeature := mql.WithFeature(context.Background(), mql.PolicyFiltersV2)
	filtersWithProviders := []*policy.Mquery{{Mql: "reads-aws", Providers: []string{"aws", "core"}}}
	filtersWithoutProviders := []*policy.Mquery{{Mql: "reads-no-resource"}}
	resolvedWithProviders := &policy.ResolvedPolicy{ExecutionJob: &policy.ExecutionJob{Queries: map[string]*policy.ExecutionQuery{
		"reads-aws-and-gcp": {Providers: []string{"aws", "gcp"}},
	}}}
	resolvedWithoutProviders := &policy.ResolvedPolicy{ExecutionJob: &policy.ExecutionJob{Queries: map[string]*policy.ExecutionQuery{
		"reads-no-resource": {},
	}}}

	// Without the feature the filters do not run by level, so nothing asks
	// for their providers. The install after the resolve is the one that runs
	// on every scan.
	t.Run("without the feature the scan installs nothing after the resolve", func(t *testing.T) {
		installs := &recordedInstalls{}
		scanner := &localAssetScanner{job: &AssetJob{Ctx: context.Background(), Asset: asset, providers: installs.forJob(true)}}

		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithProviders))
		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithoutProviders))
		assert.Empty(t, installs.requirements)
		assert.Empty(t, installs.named)
	})

	// aws is installed for the filters. The execution queries name it again,
	// and only gcp is new.
	t.Run("with the feature the scan installs the named providers, each one once", func(t *testing.T) {
		installs := &recordedInstalls{}
		scanner := &localAssetScanner{job: &AssetJob{Ctx: withFeature, Asset: asset, providers: installs.forJob(true)}}

		assert.NoError(t, filterLevelRun{scanner: scanner, namesProviders: true}.installProviders(filtersWithProviders))
		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithProviders))
		assert.Equal(t, []string{"aws", "gcp"}, installs.named)
		assert.Empty(t, installs.requirements)
	})

	// The response decides if the service names providers, not the level: a
	// level can have only filters that read no resource.
	t.Run("a level without named providers installs nothing when the response names providers", func(t *testing.T) {
		installs := &recordedInstalls{}
		scanner := &localAssetScanner{job: &AssetJob{Ctx: withFeature, Asset: asset, providers: installs.forJob(true)}}

		assert.NoError(t, filterLevelRun{scanner: scanner, namesProviders: true}.installProviders(filtersWithoutProviders))
		assert.Empty(t, installs.requirements)
		assert.Empty(t, installs.named)
	})

	t.Run("with the feature and no named providers the scan installs the requirements of the bundle, once for the job", func(t *testing.T) {
		installs := &recordedInstalls{}
		scanner := &localAssetScanner{job: &AssetJob{Ctx: withFeature, Asset: asset, providers: installs.forJob(true)}}

		assert.NoError(t, filterLevelRun{scanner: scanner}.installProviders(filtersWithoutProviders))
		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithoutProviders))
		assert.Equal(t, []bool{true}, installs.requirements)
		assert.Empty(t, installs.named)
	})

	// A service can compile the filters for the request, and send a resolved
	// policy that it stored before it named providers.
	t.Run("each place decides for itself", func(t *testing.T) {
		installs := &recordedInstalls{}
		scanner := &localAssetScanner{job: &AssetJob{Ctx: withFeature, Asset: asset, providers: installs.forJob(false)}}

		assert.NoError(t, filterLevelRun{scanner: scanner, namesProviders: true}.installProviders(filtersWithProviders))
		assert.Empty(t, installs.requirements)
		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithoutProviders))
		assert.Equal(t, []bool{false}, installs.requirements)
		assert.Equal(t, []string{"aws"}, installs.named)
	})

	t.Run("an error of the install fails the step", func(t *testing.T) {
		installs := &recordedInstalls{err: errors.New("download failed")}
		scanner := &localAssetScanner{job: &AssetJob{Ctx: withFeature, Asset: asset, providers: installs.forJob(true)}}

		assert.ErrorContains(t, filterLevelRun{scanner: scanner}.installProviders(filtersWithoutProviders), "failed to install the providers of the asset filters")
		assert.ErrorContains(t, filterLevelRun{scanner: scanner, namesProviders: true}.installProviders(filtersWithProviders), "failed to install the providers of the asset filters")
		assert.ErrorContains(t, scanner.installProvidersOfExecutionQueries(resolvedWithoutProviders), "failed to install the providers of the execution queries of the asset")
	})
}

// The assets of a job run at the same time and share the providers of the
// job. A provider is asked for once for the job, not once for each asset.
func TestJobProviders_Requirements(t *testing.T) {
	t.Run("two assets of a job install the requirements once", func(t *testing.T) {
		installs := &recordedInstalls{}
		job := installs.forJob(true)

		assert.NoError(t, job.ensureRequirements())
		assert.NoError(t, job.ensureRequirements())
		assert.Equal(t, []bool{true}, installs.requirements)
	})

	t.Run("after an error the next asset tries again", func(t *testing.T) {
		installs := &recordedInstalls{err: errors.New("download failed")}
		job := installs.forJob(false)

		assert.ErrorContains(t, job.ensureRequirements(), "download failed")
		assert.ErrorContains(t, job.ensureRequirements(), "download failed")
		assert.Equal(t, []bool{false, false}, installs.requirements)
	})

	t.Run("a job without a bundle from the server has nothing to install", func(t *testing.T) {
		job := newJobProviders(&Job{}, nil, true)

		assert.True(t, job.requirementsDone)
		assert.NoError(t, job.ensureRequirements())
	})

	// This is the job as a scan builds it: the install of the requirements
	// is Bundle.EnsureRequirements of the bundle from the server. Without
	// auto-update that call installs nothing and reports a missing provider.
	t.Run("a job with a bundle from the server installs with EnsureRequirements of that bundle", func(t *testing.T) {
		withRequirements := &Job{Bundle: &policy.Bundle{Policies: []*policy.Policy{{
			Name:    "Requires a provider",
			Require: []*policy.Requirement{{Provider: "this-provider-does-not-exist"}},
		}}}}
		withCredentials := &upstream.UpstreamConfig{Creds: &upstream.ServiceAccountCredentials{}}
		job := newJobProviders(withRequirements, withCredentials, false)

		assert.False(t, job.requirementsDone)
		assert.NoError(t, job.ensureRequirements())
		assert.True(t, job.requirementsDone)
	})
}

// core is built in, so the job never asks mql for it.
func TestJobProviders_Named(t *testing.T) {
	t.Run("the second asset asks only for the providers that the first one did not ask for", func(t *testing.T) {
		installs := &recordedInstalls{}
		job := installs.forJob(true)

		assert.NoError(t, job.ensureNamed([][]string{{"aws", "core"}, {"os"}}))
		assert.NoError(t, job.ensureNamed([][]string{{"aws"}, {"gcp", "os"}}))
		assert.Equal(t, []string{"aws", "os", "gcp"}, installs.named)
	})

	t.Run("no install when an asset needs nothing new", func(t *testing.T) {
		installs := &recordedInstalls{}
		job := installs.forJob(true)

		assert.NoError(t, job.ensureNamed([][]string{{"os"}}))
		assert.NoError(t, job.ensureNamed([][]string{{"os"}, {"core"}}))
		assert.NoError(t, job.ensureNamed(nil))
		assert.Equal(t, []string{"os"}, installs.named)
	})

	t.Run("with auto-update, after an error the next asset asks again", func(t *testing.T) {
		installs := &recordedInstalls{err: errors.New("download failed")}
		job := installs.forJob(true)

		assert.ErrorContains(t, job.ensureNamed([][]string{{"aws"}}), "failed to install provider 'aws': download failed")
		assert.ErrorContains(t, job.ensureNamed([][]string{{"aws"}}), "failed to install provider 'aws': download failed")
		assert.Equal(t, []string{"aws", "aws"}, installs.named)
	})

	// Without auto-update mql installs nothing and reports a provider that
	// is not there. The scan goes on, as for a requirement of a bundle, and
	// the job reports each missing provider once.
	t.Run("without auto-update a missing provider is reported once and does not fail the asset", func(t *testing.T) {
		installs := &recordedInstalls{err: errors.New("provider is not installed")}
		job := installs.forJob(false)

		assert.NoError(t, job.ensureNamed([][]string{{"aws"}}))
		assert.NoError(t, job.ensureNamed([][]string{{"aws"}}))
		assert.Equal(t, []string{"aws"}, installs.named)
	})
}

func TestInstallsRequirementsBeforeScan(t *testing.T) {
	withRequirements := &Job{Bundle: &policy.Bundle{Policies: []*policy.Policy{{
		Require: []*policy.Requirement{{Provider: "os"}},
	}}}}
	withCredentials := &upstream.UpstreamConfig{Creds: &upstream.ServiceAccountCredentials{}}
	withFeature := mql.WithFeature(context.Background(), mql.PolicyFiltersV2)

	t.Run("without the feature, as before: a bundle from the server with requirements", func(t *testing.T) {
		assert.True(t, installsRequirementsBeforeScan(context.Background(), withRequirements, withCredentials))
	})

	t.Run("with the feature each asset installs what the service names", func(t *testing.T) {
		assert.False(t, installsRequirementsBeforeScan(withFeature, withRequirements, withCredentials))
	})

	t.Run("never without an upstream, without credentials, without a bundle or without requirements", func(t *testing.T) {
		assert.False(t, installsRequirementsBeforeScan(context.Background(), withRequirements, nil))
		assert.False(t, installsRequirementsBeforeScan(context.Background(), withRequirements, &upstream.UpstreamConfig{}))
		assert.False(t, installsRequirementsBeforeScan(context.Background(), &Job{}, withCredentials))
		assert.False(t, installsRequirementsBeforeScan(context.Background(), &Job{Bundle: &policy.Bundle{}}, withCredentials))
	})
}
