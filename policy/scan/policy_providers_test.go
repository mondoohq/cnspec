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
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/upstream"
)

// recordedInstall stands in for the install of every provider that the bundle
// of a job requires. It records the auto-update value of each call.
type recordedInstall struct {
	calls []bool
	err   error
}

func (r *recordedInstall) install(autoUpdate bool) error {
	r.calls = append(r.calls, autoUpdate)
	return r.err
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

// The filters and the execution queries name a provider that does not exist.
// An install of it fails. So "no error" proves that the scan did not try to
// install it.
func TestInstallProvidersOfFiltersAndExecutionQueries(t *testing.T) {
	asset := &inventory.Asset{Mrn: "asset1"}
	withFeature := mql.WithFeature(context.Background(), mql.PolicyFiltersV2)
	filtersWithProviders := []*policy.Mquery{{Mql: "reads-a-provider", Providers: []string{"this-provider-does-not-exist"}}}
	filtersWithoutProviders := []*policy.Mquery{{Mql: "reads-a-provider"}}
	resolvedWithProviders := &policy.ResolvedPolicy{ExecutionJob: &policy.ExecutionJob{Queries: map[string]*policy.ExecutionQuery{
		"reads-a-provider": {Providers: []string{"this-provider-does-not-exist"}},
	}}}
	resolvedWithoutProviders := &policy.ResolvedPolicy{ExecutionJob: &policy.ExecutionJob{Queries: map[string]*policy.ExecutionQuery{
		"reads-a-provider": {},
	}}}

	// Without the feature the filters do not run by level, so nothing asks
	// for their providers. The install after the resolve is the one that runs
	// on every scan.
	t.Run("without the feature the scan installs nothing after the resolve, also with auto-update", func(t *testing.T) {
		requirements := &recordedInstall{}
		scanner := &localAssetScanner{autoUpdate: true, job: &AssetJob{
			Ctx:          context.Background(),
			Asset:        asset,
			requirements: &jobRequirements{install: requirements.install, autoUpdate: true},
		}}

		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithProviders))
		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithoutProviders))
		assert.Empty(t, requirements.calls)
	})

	t.Run("with the feature and named providers the scan does not use the requirements of the bundle", func(t *testing.T) {
		// Without auto-update the named provider is not installed, only
		// reported.
		requirements := &recordedInstall{}
		scanner := &localAssetScanner{job: &AssetJob{
			Ctx:          withFeature,
			Asset:        asset,
			requirements: &jobRequirements{install: requirements.install},
		}}

		assert.NoError(t, filterLevelRun{scanner: scanner, namesProviders: true}.installProviders(filtersWithProviders))
		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithProviders))
		assert.Empty(t, requirements.calls)
	})

	// The response decides if the service names providers, not the level: a
	// level can have only filters that read no resource.
	t.Run("a level without named providers does not use the requirements when the response names providers", func(t *testing.T) {
		requirements := &recordedInstall{}
		scanner := &localAssetScanner{autoUpdate: true, job: &AssetJob{
			Ctx:          withFeature,
			Asset:        asset,
			requirements: &jobRequirements{install: requirements.install, autoUpdate: true},
		}}

		assert.NoError(t, filterLevelRun{scanner: scanner, namesProviders: true}.installProviders(filtersWithoutProviders))
		assert.Empty(t, requirements.calls)
	})

	t.Run("with the feature and no named providers the scan installs the requirements of the bundle, once for the job", func(t *testing.T) {
		requirements := &recordedInstall{}
		scanner := &localAssetScanner{autoUpdate: true, job: &AssetJob{
			Ctx:          withFeature,
			Asset:        asset,
			requirements: &jobRequirements{install: requirements.install, autoUpdate: true},
		}}

		assert.NoError(t, filterLevelRun{scanner: scanner}.installProviders(filtersWithoutProviders))
		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithoutProviders))
		assert.Equal(t, []bool{true}, requirements.calls)
	})

	// A service can compile the filters for the request, and send a resolved
	// policy that it stored before it named providers.
	t.Run("each place decides for itself", func(t *testing.T) {
		requirements := &recordedInstall{}
		scanner := &localAssetScanner{job: &AssetJob{
			Ctx:          withFeature,
			Asset:        asset,
			requirements: &jobRequirements{install: requirements.install},
		}}

		assert.NoError(t, filterLevelRun{scanner: scanner, namesProviders: true}.installProviders(filtersWithProviders))
		assert.Empty(t, requirements.calls)
		assert.NoError(t, scanner.installProvidersOfExecutionQueries(resolvedWithoutProviders))
		assert.Equal(t, []bool{false}, requirements.calls)
	})

	t.Run("an error of the install fails the step", func(t *testing.T) {
		requirements := &recordedInstall{err: errors.New("download failed")}
		scanner := &localAssetScanner{job: &AssetJob{
			Ctx:          withFeature,
			Asset:        asset,
			requirements: &jobRequirements{install: requirements.install},
		}}

		assert.ErrorContains(t, filterLevelRun{scanner: scanner}.installProviders(filtersWithoutProviders), "failed to install the providers of the asset filters")
		assert.ErrorContains(t, scanner.installProvidersOfExecutionQueries(resolvedWithoutProviders), "failed to install the providers of the execution queries of the asset")
	})
}

func TestJobRequirements(t *testing.T) {
	t.Run("two assets of a job install the requirements once", func(t *testing.T) {
		install := &recordedInstall{}
		requirements := &jobRequirements{install: install.install, autoUpdate: true}

		assert.NoError(t, requirements.ensure())
		assert.NoError(t, requirements.ensure())
		assert.Equal(t, []bool{true}, install.calls)
	})

	t.Run("after an error the next asset tries again", func(t *testing.T) {
		install := &recordedInstall{err: errors.New("download failed")}
		requirements := &jobRequirements{install: install.install}

		assert.ErrorContains(t, requirements.ensure(), "download failed")
		assert.ErrorContains(t, requirements.ensure(), "download failed")
		assert.Equal(t, []bool{false, false}, install.calls)
	})

	t.Run("a job without a bundle from the server has nothing to install", func(t *testing.T) {
		requirements := newJobRequirements(&Job{}, nil, true)

		assert.NoError(t, requirements.ensure())
		assert.True(t, requirements.done)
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
