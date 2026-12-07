// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy"
)

func TestAppliedPolicies(t *testing.T) {
	resolved := &policy.ResolvedPolicy{CollectorJob: &policy.CollectorJob{ReportingJobs: map[string]*policy.ReportingJob{
		"uuid-1": {QrId: "root"},
		"uuid-2": {QrId: "//policy.api.mondoo.app/policies/linux-security"},
		"uuid-3": {QrId: "//policy.api.mondoo.app/queries/sshd-config"},
	}}}

	assert.Equal(t, map[string]struct{}{
		"root": {},
		"//policy.api.mondoo.app/policies/linux-security": {},
		"//policy.api.mondoo.app/queries/sshd-config":     {},
	}, appliedPolicies(resolved))

	assert.Empty(t, appliedPolicies(nil))
}

func TestProvidersOfExecutionQueries(t *testing.T) {
	t.Run("the providers of all execution queries, sorted and once each", func(t *testing.T) {
		resolved := &policy.ResolvedPolicy{ExecutionJob: &policy.ExecutionJob{Queries: map[string]*policy.ExecutionQuery{
			"sshd-installed": {Providers: []string{"os"}},
			"asset-has-purl": {Providers: []string{"core", "os"}},
			"mx-records":     {Providers: []string{"network"}},
			"one-equals-one": {},
		}}}

		names, known := providersOfExecutionQueries(resolved)

		assert.True(t, known)
		assert.Equal(t, []string{"core", "network", "os"}, names)
	})

	// A service that does not set the field, or a resolved policy that was
	// stored before the field existed.
	t.Run("not known when no execution query names a provider", func(t *testing.T) {
		resolved := &policy.ResolvedPolicy{ExecutionJob: &policy.ExecutionJob{Queries: map[string]*policy.ExecutionQuery{
			"sshd-installed": {},
			"mx-records":     {},
		}}}

		names, known := providersOfExecutionQueries(resolved)

		assert.False(t, known)
		assert.Empty(t, names)
	})

	t.Run("not known without execution queries", func(t *testing.T) {
		names, known := providersOfExecutionQueries(nil)

		assert.False(t, known)
		assert.Empty(t, names)
	})
}

func TestWithoutProviders(t *testing.T) {
	assert.Equal(t, []string{"network", "os"}, withoutProviders([]string{"core", "network", "os"}, []string{"core", "mock", "sbom"}))
	assert.Equal(t, []string{"os"}, withoutProviders([]string{"os"}, nil))
	assert.Equal(t, []string{}, withoutProviders([]string{"core"}, []string{"core"}))
}

// The bundle of the space requires aws for the policy that applies to the
// asset. The policy reads aws only in a variant for another platform, so the
// execution queries of this asset read the os provider only.
func TestProvidersToInstall(t *testing.T) {
	bundle := &policy.Bundle{Policies: []*policy.Policy{{
		Mrn:     "//policy.api.mondoo.app/policies/linux-security",
		Require: []*policy.Requirement{{Provider: "os"}, {Provider: "aws"}},
	}}}
	appliedPolicy := &policy.CollectorJob{ReportingJobs: map[string]*policy.ReportingJob{
		"uuid-1": {QrId: "//policy.api.mondoo.app/policies/linux-security"},
	}}
	scanner := &localAssetScanner{job: &AssetJob{Bundle: bundle}}

	t.Run("the providers of the execution queries, without the built-in ones and without `require`", func(t *testing.T) {
		resolved := &policy.ResolvedPolicy{
			CollectorJob: appliedPolicy,
			ExecutionJob: &policy.ExecutionJob{Queries: map[string]*policy.ExecutionQuery{
				"asset-has-purl": {Providers: []string{"core", "os"}},
			}},
		}

		assert.Equal(t, []string{"os"}, scanner.providersToInstall(resolved))
	})

	t.Run("the `require` lists of the applied policies when the execution queries name no provider", func(t *testing.T) {
		resolved := &policy.ResolvedPolicy{
			CollectorJob: appliedPolicy,
			ExecutionJob: &policy.ExecutionJob{Queries: map[string]*policy.ExecutionQuery{
				"asset-has-purl": {},
			}},
		}

		assert.Equal(t, []string{"aws", "os"}, scanner.providersToInstall(resolved))
	})

	t.Run("nothing without providers and without the bundle of the space", func(t *testing.T) {
		withoutBundle := &localAssetScanner{job: &AssetJob{}}

		assert.Empty(t, withoutBundle.providersToInstall(&policy.ResolvedPolicy{CollectorJob: appliedPolicy}))
	})
}

// A scan without an upstream installs nothing after the resolve, also when
// the resolved policy names providers. A scan with an upstream and nothing to
// install does not fail.
func TestInstallProvidersOfResolvedPolicy_NothingToInstall(t *testing.T) {
	namesProviders := &policy.ResolvedPolicy{ExecutionJob: &policy.ExecutionJob{Queries: map[string]*policy.ExecutionQuery{
		"sshd-installed": {Providers: []string{"not-a-provider"}},
	}}}
	withoutUpstream := &localAssetScanner{job: &AssetJob{}, services: &policy.LocalServices{}, autoUpdate: true}
	assert.NoError(t, withoutUpstream.installProvidersOfResolvedPolicy(namesProviders))

	withoutBundle := &localAssetScanner{job: &AssetJob{}, services: &policy.LocalServices{Upstream: &policy.Services{}}, autoUpdate: true}
	assert.NoError(t, withoutBundle.installProvidersOfResolvedPolicy(&policy.ResolvedPolicy{}))

	// Without auto-update a scan installs nothing.
	withoutAutoUpdate := &localAssetScanner{job: &AssetJob{}, services: &policy.LocalServices{Upstream: &policy.Services{}}}
	assert.NoError(t, withoutAutoUpdate.installProvidersOfResolvedPolicy(namesProviders))
}
