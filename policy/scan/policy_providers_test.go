// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/upstream"
)

// recordedInstaller is the installer of a scan job in these tests. It records
// each install of the requirements, with its auto-update value, and the name
// of each provider that the job asked for.
type recordedInstaller struct {
	mu           sync.Mutex
	requirements []bool
	named        []string
	err          error
}

func (r *recordedInstaller) installRequirements(autoUpdate bool) error {
	r.requirements = append(r.requirements, autoUpdate)
	return r.err
}

func (r *recordedInstaller) installProvider(name string, _ bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.named = append(r.named, name)
	return r.err
}

// forJob returns the providers of a scan job that install with the record.
func (r *recordedInstaller) forJob() *jobProviders {
	return &jobProviders{installer: r, autoUpdate: true, namedDone: map[string]bool{}}
}

func TestProvidersToInstall(t *testing.T) {
	builtIn := []string{"core"}

	t.Run("the named providers, sorted and once each, without the built-in ones", func(t *testing.T) {
		assert.Equal(t, []string{"aws", "network", "os"}, providersToInstall([]string{"os", "core", "os", "network", "aws", "core"}, builtIn))
	})

	t.Run("nothing to install when every named provider is built in", func(t *testing.T) {
		assert.Empty(t, providersToInstall([]string{"core"}, builtIn))
	})

	t.Run("nothing to install without named providers", func(t *testing.T) {
		assert.Empty(t, providersToInstall(nil, builtIn))
	})
}

func TestProvidersOfFilters(t *testing.T) {
	filters := []*policy.Mquery{
		{Mql: `asset.family.contains("unix")`, Providers: []string{"core"}},
		{Mql: `asset.platform == "terraform-plan" && terraform.plan.resourceChanges != empty`, Providers: []string{"core", "terraform"}},
		{Mql: `1 == 1`},
	}

	assert.Equal(t, []string{"core", "core", "terraform"}, providersOfFilters(filters))
	assert.Empty(t, providersOfFilters([]*policy.Mquery{{Mql: `1 == 1`}}))
	assert.Empty(t, providersOfFilters(nil))
}

func TestProvidersOfExecutionQueries(t *testing.T) {
	resolved := &policy.ResolvedPolicy{ExecutionJob: &policy.ExecutionJob{Queries: map[string]*policy.ExecutionQuery{
		"asset-has-purl": {Providers: []string{"core", "os"}},
	}}}

	assert.Equal(t, []string{"core", "os"}, providersOfExecutionQueries(resolved))
	assert.Empty(t, providersOfExecutionQueries(&policy.ResolvedPolicy{ExecutionJob: &policy.ExecutionJob{Queries: map[string]*policy.ExecutionQuery{"no-resource": {}}}}))
	assert.Empty(t, providersOfExecutionQueries(&policy.ResolvedPolicy{}))
}

// core is built in, so the scan never asks for it.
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
		installer := &recordedInstaller{}
		scanner := &localAssetScanner{job: &AssetJob{Ctx: context.Background(), Asset: asset, providers: installer.forJob()}}

		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithProviders))
		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithoutProviders))
		assert.Empty(t, installer.requirements)
		assert.Empty(t, installer.named)
	})

	// aws is installed for the filters. The execution queries name it again,
	// and only gcp is new.
	t.Run("with the feature the scan installs the named providers, each one once", func(t *testing.T) {
		installer := &recordedInstaller{}
		scanner := &localAssetScanner{job: &AssetJob{Ctx: withFeature, Asset: asset, providers: installer.forJob()}}

		assert.NoError(t, filterLevelRun{scanner: scanner, namesProviders: true}.installProviders(filtersWithProviders))
		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithProviders))
		assert.Equal(t, []string{"aws", "gcp"}, installer.named)
		assert.Empty(t, installer.requirements)
	})

	// The response decides if the service names providers, not the level: a
	// level can have only filters that read no resource.
	t.Run("a level without named providers installs nothing when the response names providers", func(t *testing.T) {
		installer := &recordedInstaller{}
		scanner := &localAssetScanner{job: &AssetJob{Ctx: withFeature, Asset: asset, providers: installer.forJob()}}

		assert.NoError(t, filterLevelRun{scanner: scanner, namesProviders: true}.installProviders(filtersWithoutProviders))
		assert.Empty(t, installer.requirements)
		assert.Empty(t, installer.named)
	})

	t.Run("no named providers: the scan installs the requirements of the bundle, once for the job", func(t *testing.T) {
		installer := &recordedInstaller{}
		scanner := &localAssetScanner{job: &AssetJob{Ctx: withFeature, Asset: asset, providers: installer.forJob()}}

		assert.NoError(t, filterLevelRun{scanner: scanner}.installProviders(filtersWithoutProviders))
		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithoutProviders))
		assert.Equal(t, []bool{true}, installer.requirements)
		assert.Empty(t, installer.named)
	})

	// A service can compile the filters for the request, and send a resolved
	// policy that it stored before it named providers.
	t.Run("each place decides for itself", func(t *testing.T) {
		installer := &recordedInstaller{}
		scanner := &localAssetScanner{job: &AssetJob{Ctx: withFeature, Asset: asset, providers: installer.forJob()}}

		assert.NoError(t, filterLevelRun{scanner: scanner, namesProviders: true}.installProviders(filtersWithProviders))
		assert.Empty(t, installer.requirements)
		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithoutProviders))
		assert.Equal(t, []bool{true}, installer.requirements)
		assert.Equal(t, []string{"aws"}, installer.named)
	})

	// A host without a way to the registry must still be scanned with the
	// providers it has.
	t.Run("a named provider that cannot be installed does not fail the asset", func(t *testing.T) {
		installer := &recordedInstaller{err: errors.New("no route to the registry")}
		scanner := &localAssetScanner{job: &AssetJob{Ctx: withFeature, Asset: asset, providers: installer.forJob()}}

		assert.NoError(t, filterLevelRun{scanner: scanner, namesProviders: true}.installProviders(filtersWithProviders))
		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithProviders))
		assert.Equal(t, []string{"aws", "gcp"}, installer.named)
	})

	// This is what a scan without the feature does when a requirement cannot
	// be installed.
	t.Run("requirements that cannot be installed fail the step", func(t *testing.T) {
		installer := &recordedInstaller{err: errors.New("download failed")}
		scanner := &localAssetScanner{job: &AssetJob{Ctx: withFeature, Asset: asset, providers: installer.forJob()}}

		assert.ErrorContains(t, filterLevelRun{scanner: scanner}.installProviders(filtersWithoutProviders), "failed to install the providers of the asset filters: failed to ensure policy requirements: download failed")
		assert.ErrorContains(t, scanner.installProvidersOfExecutionQueries(resolvedWithoutProviders), "failed to install the providers of the execution queries of the asset: failed to ensure policy requirements: download failed")
	})
}

// The assets of a job run at the same time and share the providers of the
// job. A provider is asked for once for the job, not once for each asset.
func TestJobProviders_Requirements(t *testing.T) {
	t.Run("two assets of a job install the requirements once", func(t *testing.T) {
		installer := &recordedInstaller{}
		job := installer.forJob()

		assert.NoError(t, job.ensureRequirements())
		assert.NoError(t, job.ensureRequirements())
		assert.Equal(t, []bool{true}, installer.requirements)
	})

	t.Run("after an error the next asset tries again", func(t *testing.T) {
		installer := &recordedInstaller{err: errors.New("download failed")}
		job := installer.forJob()

		assert.ErrorContains(t, job.ensureRequirements(), "download failed")
		assert.ErrorContains(t, job.ensureRequirements(), "download failed")
		assert.Equal(t, []bool{true, true}, installer.requirements)
	})

	t.Run("a job without a bundle from the server has nothing to install", func(t *testing.T) {
		job := newJobProviders(&Job{}, nil, true)

		assert.True(t, job.requirementsDone)
		assert.NoError(t, job.ensureRequirements())
	})

	// The job as a scan builds it, with the installer of production: the
	// install of the requirements is Bundle.EnsureRequirements of the bundle
	// from the server. Auto-update is off, so that call installs nothing and
	// reports the provider that is not there.
	t.Run("the job of a scan installs with EnsureRequirements of its bundle", func(t *testing.T) {
		withRequirements := &Job{Bundle: &policy.Bundle{Policies: []*policy.Policy{{
			Name:    "Requires a provider",
			Require: []*policy.Requirement{{Provider: "not-installed-required"}},
		}}}}
		withCredentials := &upstream.UpstreamConfig{Creds: &upstream.ServiceAccountCredentials{}}
		job := newJobProviders(withRequirements, withCredentials, false)

		assert.Equal(t, mqlProviderInstaller{bundle: withRequirements.Bundle}, job.installer)
		assert.False(t, job.requirementsDone)
		assert.NoError(t, job.ensureRequirements())
		assert.True(t, job.requirementsDone)
	})
}

// core is built in, so the job never asks for it.
func TestJobProviders_Named(t *testing.T) {
	t.Run("the second asset asks only for the providers that the first one did not ask for", func(t *testing.T) {
		installer := &recordedInstaller{}
		job := installer.forJob()

		job.ensureNamed([]string{"aws", "core", "os"})
		job.ensureNamed([]string{"aws", "gcp", "os"})
		assert.Equal(t, []string{"aws", "os", "gcp"}, installer.named)
	})

	t.Run("no install when an asset needs nothing new", func(t *testing.T) {
		installer := &recordedInstaller{}
		job := installer.forJob()

		job.ensureNamed([]string{"os"})
		job.ensureNamed([]string{"os", "core"})
		job.ensureNamed(nil)
		assert.Equal(t, []string{"os"}, installer.named)
	})

	// One failed download for a job, not one for each asset.
	t.Run("a provider that cannot be installed is asked for once", func(t *testing.T) {
		installer := &recordedInstaller{err: errors.New("no route to the registry")}
		job := installer.forJob()

		job.ensureNamed([]string{"aws"})
		job.ensureNamed([]string{"aws"})
		assert.Equal(t, []string{"aws"}, installer.named)
	})

	t.Run("fifty assets at the same time ask for each provider once", func(t *testing.T) {
		installer := &recordedInstaller{}
		job := installer.forJob()

		var assets sync.WaitGroup
		for range 50 {
			assets.Go(func() { job.ensureNamed([]string{"aws", "os"}) })
		}
		assets.Wait()

		assert.Equal(t, []string{"aws", "os"}, installer.named)
	})

	// The installer of production asks mql. Auto-update is off, so mql
	// installs nothing and returns an error for a provider that is not there.
	t.Run("the installer of production asks mql for the provider", func(t *testing.T) {
		err := mqlProviderInstaller{}.installProvider("not-installed-named", false)

		assert.ErrorContains(t, err, "cannot find installed provider")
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
