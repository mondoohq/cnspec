// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
	"go.mondoo.com/mql/providers-sdk/v1/upstream"
)

// The filters of a response in which the service knows the providers of
// every filter but notListed.
var (
	isUnix          = &policy.Mquery{CodeId: "is-unix"}
	hasSshd         = &policy.Mquery{CodeId: "has-sshd"}
	azureTag        = &policy.Mquery{CodeId: "azure-tag"}
	awsAndAzure     = &policy.Mquery{CodeId: "aws-and-azure"}
	notListed       = &policy.Mquery{CodeId: "not-listed"}
	listedProviders = []*policy.FilterProviders{
		{CodeId: "is-unix"},
		{CodeId: "has-sshd", Providers: []string{"os"}},
		{CodeId: "azure-tag", Providers: []string{"azure"}},
		{CodeId: "aws-and-azure", Providers: []string{"aws", "azure"}},
	}
)

func TestAssetFilterSchemas_ProvidersOf(t *testing.T) {
	known := newAssetFilterSchemas(nil, &policy.GetPolicyFiltersV2Resp{ProvidersKnown: true, Providers: listedProviders})

	t.Run("the providers of the filters of the level, sorted and once each", func(t *testing.T) {
		names, ok := known.providersOf([]*policy.Mquery{hasSshd, azureTag, awsAndAzure, isUnix})

		assert.True(t, ok)
		assert.Equal(t, []string{"aws", "azure", "os"}, names)
	})

	t.Run("filters of built-in resources need no provider", func(t *testing.T) {
		names, ok := known.providersOf([]*policy.Mquery{isUnix})

		assert.True(t, ok)
		assert.Empty(t, names)
	})

	t.Run("no providers of filters that are not in the level", func(t *testing.T) {
		names, ok := known.providersOf([]*policy.Mquery{hasSshd})

		assert.True(t, ok)
		assert.Equal(t, []string{"os"}, names)
	})

	t.Run("one filter that is not listed makes the level not known", func(t *testing.T) {
		names, ok := known.providersOf([]*policy.Mquery{hasSshd, notListed})

		assert.False(t, ok)
		assert.Empty(t, names)
	})

	t.Run("without providers_known no level is known", func(t *testing.T) {
		notKnown := newAssetFilterSchemas(nil, &policy.GetPolicyFiltersV2Resp{Providers: listedProviders})

		names, ok := notKnown.providersOf([]*policy.Mquery{hasSshd})

		assert.False(t, ok)
		assert.Empty(t, names)
	})
}

func TestInstallsSchemasBeforeScan(t *testing.T) {
	withRequirements := &Job{Bundle: &policy.Bundle{Policies: []*policy.Policy{{Require: []*policy.Requirement{{Provider: "azure"}}}}}}
	withoutRequirements := &Job{Bundle: &policy.Bundle{Policies: []*policy.Policy{{}}}}
	platform := &upstream.UpstreamConfig{Creds: &upstream.ServiceAccountCredentials{}}
	featureOff := context.Background()
	featureOn := mql.WithFeature(context.Background(), mql.PolicyFiltersV2)

	// Without the feature the scan is as before: every schema, before the scan.
	assert.True(t, installsSchemasBeforeScan(featureOff, withRequirements, platform))
	// With the feature the scan installs the schemas for the filters it runs.
	assert.False(t, installsSchemasBeforeScan(featureOn, withRequirements, platform))

	assert.False(t, installsSchemasBeforeScan(featureOff, withoutRequirements, platform))
	assert.False(t, installsSchemasBeforeScan(featureOff, &Job{}, platform))
	assert.False(t, installsSchemasBeforeScan(featureOff, withRequirements, nil))
	assert.False(t, installsSchemasBeforeScan(featureOff, withRequirements, &upstream.UpstreamConfig{}))
}

func TestNewFilterSchemaInstalls(t *testing.T) {
	bundle := &policy.Bundle{Policies: []*policy.Policy{{Require: []*policy.Requirement{{Provider: "azure"}}}}}
	platform := &upstream.UpstreamConfig{Creds: &upstream.ServiceAccountCredentials{}}

	t.Run("a bundle from the server is the fallback for filters that are not known", func(t *testing.T) {
		installs := newFilterSchemaInstalls(&Job{Bundle: bundle}, platform, true)

		assert.Same(t, bundle, installs.bundle)
		assert.True(t, installs.autoUpdate)
	})

	t.Run("a local bundle is not: its requirements are installed before it compiles", func(t *testing.T) {
		installs := newFilterSchemaInstalls(&Job{Bundle: bundle}, nil, true)

		assert.Nil(t, installs.bundle)
	})
}

func TestFilterSchemaInstalls(t *testing.T) {
	t.Run("a provider is handled once for the job", func(t *testing.T) {
		installs := &filterSchemaInstalls{done: map[string]struct{}{"os": {}}}

		assert.Equal(t, []string{"azure"}, installs.notDone([]string{"azure", "os"}))
		assert.Empty(t, installs.notDone([]string{"os"}))
	})

	t.Run("nothing to install", func(t *testing.T) {
		installs := newFilterSchemaInstalls(&Job{}, nil, true)

		assert.NoError(t, installs.ensureProviders(nil))
		assert.NoError(t, installs.ensureRequirements())
		assert.False(t, installs.requirementsDone)
	})
}

// knownProvidersUpstream answers GetPolicyFiltersV2 with the providers of
// each filter. All filters read built-in resources only.
type knownProvidersUpstream struct {
	policy.PolicyHub
}

func (knownProvidersUpstream) GetPolicyFiltersV2(context.Context, *policy.GetPolicyFiltersV2Req) (*policy.GetPolicyFiltersV2Resp, error) {
	return &policy.GetPolicyFiltersV2Resp{
		Filters: []*policy.Mquery{
			{CodeId: "group", Mql: "1 == 1"},
			{CodeId: "query", Mql: "2 == 2"},
		},
		Dependencies:   []*policy.FilterDependency{{CodeId: "query", DependsOn: []string{"group"}}},
		ProvidersKnown: true,
		Providers:      []*policy.FilterProviders{{CodeId: "group"}, {CodeId: "query"}},
	}, nil
}

func TestMatchingFiltersV2_ProvidersKnown(t *testing.T) {
	s := filtersScanner(mql.DefaultFeatures, knownProvidersUpstream{})
	s.Runtime = testutils.LinuxMock()

	matching, err := s.matchingFiltersV2(s.services, 5*time.Second)
	require.NoError(t, err)

	require.Len(t, matching, 2)
	assert.Equal(t, "group", matching[0].CodeId)
	assert.Equal(t, "query", matching[1].CodeId)
	// No filter reads a provider, so the scan handled none.
	assert.Empty(t, s.job.filterSchemas.done)
	assert.False(t, s.job.filterSchemas.requirementsDone)
}
