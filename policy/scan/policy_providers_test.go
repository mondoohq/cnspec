// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/upstream"
)

// These tests have no stand-in for mql. Auto-update is off in them, so mql
// installs nothing: it reports a provider that is not there, and the scan
// goes on. The providers that a test names do not exist, so that the result
// does not depend on what is installed on the machine. What a job did is read
// from its own record: requirementsDone and namedDone.

// jobWithRequirements returns the providers of a scan job whose bundle
// requires a provider.
func jobWithRequirements() *jobProviders {
	return &jobProviders{
		bundle: &policy.Bundle{Policies: []*policy.Policy{{
			Name:    "Requires a provider",
			Require: []*policy.Requirement{{Provider: "not-installed-required"}},
		}}},
		namedDone: map[string]bool{},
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

// core is built in, so the scan never asks mql for it.
func TestInstallProvidersOfFiltersAndExecutionQueries(t *testing.T) {
	asset := &inventory.Asset{Mrn: "asset1"}
	withFeature := mql.WithFeature(context.Background(), mql.PolicyFiltersV2)
	filtersWithProviders := []*policy.Mquery{{Mql: "reads-a", Providers: []string{"not-installed-a", "core"}}}
	filtersWithoutProviders := []*policy.Mquery{{Mql: "reads-no-resource"}}
	resolvedWithProviders := &policy.ResolvedPolicy{ExecutionJob: &policy.ExecutionJob{Queries: map[string]*policy.ExecutionQuery{
		"reads-a-and-b": {Providers: []string{"not-installed-a", "not-installed-b"}},
	}}}
	resolvedWithoutProviders := &policy.ResolvedPolicy{ExecutionJob: &policy.ExecutionJob{Queries: map[string]*policy.ExecutionQuery{
		"reads-no-resource": {},
	}}}

	// Without the feature the filters do not run by level, so nothing asks
	// for their providers. The install after the resolve is the one that runs
	// on every scan.
	t.Run("without the feature the scan installs nothing after the resolve", func(t *testing.T) {
		job := jobWithRequirements()
		scanner := &localAssetScanner{job: &AssetJob{Ctx: context.Background(), Asset: asset, providers: job}}

		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithProviders))
		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithoutProviders))
		assert.False(t, job.requirementsDone)
		assert.Empty(t, job.namedDone)
	})

	t.Run("with the feature the scan asks for the named providers and not for the requirements", func(t *testing.T) {
		job := jobWithRequirements()
		scanner := &localAssetScanner{job: &AssetJob{Ctx: withFeature, Asset: asset, providers: job}}

		assert.NoError(t, filterLevelRun{scanner: scanner, namesProviders: true}.installProviders(filtersWithProviders))
		assert.Equal(t, map[string]bool{"not-installed-a": true}, job.namedDone)
		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithProviders))
		assert.Equal(t, map[string]bool{"not-installed-a": true, "not-installed-b": true}, job.namedDone)
		assert.False(t, job.requirementsDone)
	})

	// The response decides if the service names providers, not the level: a
	// level can have only filters that read no resource.
	t.Run("a level without named providers installs nothing when the response names providers", func(t *testing.T) {
		job := jobWithRequirements()
		scanner := &localAssetScanner{job: &AssetJob{Ctx: withFeature, Asset: asset, providers: job}}

		assert.NoError(t, filterLevelRun{scanner: scanner, namesProviders: true}.installProviders(filtersWithoutProviders))
		assert.False(t, job.requirementsDone)
		assert.Empty(t, job.namedDone)
	})

	t.Run("filters without named providers: the scan installs the requirements of the bundle", func(t *testing.T) {
		job := jobWithRequirements()
		scanner := &localAssetScanner{job: &AssetJob{Ctx: withFeature, Asset: asset, providers: job}}

		assert.NoError(t, filterLevelRun{scanner: scanner}.installProviders(filtersWithoutProviders))
		assert.True(t, job.requirementsDone)
		assert.Empty(t, job.namedDone)
	})

	// A service can send a resolved policy that it stored before it named
	// providers.
	t.Run("execution queries without named providers: the scan installs the requirements of the bundle", func(t *testing.T) {
		job := jobWithRequirements()
		scanner := &localAssetScanner{job: &AssetJob{Ctx: withFeature, Asset: asset, providers: job}}

		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithoutProviders))
		assert.True(t, job.requirementsDone)
		assert.Empty(t, job.namedDone)
	})

	// The two places decide for themselves: the filters name providers, the
	// resolved policy does not.
	t.Run("each place decides for itself", func(t *testing.T) {
		job := jobWithRequirements()
		scanner := &localAssetScanner{job: &AssetJob{Ctx: withFeature, Asset: asset, providers: job}}

		assert.NoError(t, filterLevelRun{scanner: scanner, namesProviders: true}.installProviders(filtersWithProviders))
		assert.False(t, job.requirementsDone)
		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithoutProviders))
		assert.True(t, job.requirementsDone)
		assert.Equal(t, map[string]bool{"not-installed-a": true}, job.namedDone)
	})
}

// The assets of a job run at the same time and share the providers of the
// job.
func TestJobProviders_Requirements(t *testing.T) {
	// The job as a scan builds it. The install of the requirements is
	// Bundle.EnsureRequirements of the bundle from the server.
	t.Run("a job with a bundle from the server installs the requirements of that bundle", func(t *testing.T) {
		withRequirements := &Job{Bundle: &policy.Bundle{Policies: []*policy.Policy{{
			Name:    "Requires a provider",
			Require: []*policy.Requirement{{Provider: "not-installed-required"}},
		}}}}
		withCredentials := &upstream.UpstreamConfig{Creds: &upstream.ServiceAccountCredentials{}}
		job := newJobProviders(withRequirements, withCredentials, false)

		assert.False(t, job.requirementsDone)
		assert.NoError(t, job.ensureRequirements())
		assert.True(t, job.requirementsDone)
		assert.NoError(t, job.ensureRequirements())
	})

	t.Run("a job without a bundle from the server has nothing to install", func(t *testing.T) {
		job := newJobProviders(&Job{}, nil, true)

		assert.True(t, job.requirementsDone)
		assert.NoError(t, job.ensureRequirements())
	})
}

func TestJobProviders_Named(t *testing.T) {
	// Without auto-update a provider that is not there does not fail the
	// asset, as for a requirement of a bundle.
	t.Run("the job records each named provider that it asked for, without the built-in ones", func(t *testing.T) {
		job := jobWithRequirements()

		assert.NoError(t, job.ensureNamed([][]string{{"not-installed-a", "core"}, {"not-installed-b"}}))
		assert.Equal(t, map[string]bool{"not-installed-a": true, "not-installed-b": true}, job.namedDone)
	})

	t.Run("a second asset adds only what is new", func(t *testing.T) {
		job := jobWithRequirements()

		assert.NoError(t, job.ensureNamed([][]string{{"not-installed-a"}}))
		assert.NoError(t, job.ensureNamed([][]string{{"not-installed-a"}, {"not-installed-b"}}))
		assert.NoError(t, job.ensureNamed(nil))
		assert.Equal(t, map[string]bool{"not-installed-a": true, "not-installed-b": true}, job.namedDone)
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
