// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func requiredBundle() *Bundle {
	return &Bundle{
		Policies: []*Policy{
			{Mrn: "linux-security", Name: "Linux", Require: []*Requirement{{Provider: "os"}}},
			{Mrn: "eks-security", Name: "EKS", Require: []*Requirement{{Provider: "k8s"}, {Provider: "aws"}}},
			{Mrn: "azure-security", Name: "Azure", Require: []*Requirement{{Provider: "azure"}}},
			{Mrn: "no-requirements", Name: "None"},
			// A requirement that is not a provider is not installed.
			{Mrn: "other-requirement", Name: "Other", Require: []*Requirement{{Id: "something-else"}}},
		},
		Packs: []*QueryPack{
			{Mrn: "linux-inventory", Name: "Inventory", Require: []*Requirement{{Provider: "os"}, {Provider: "network"}}},
		},
	}
}

func owners(mrns ...string) map[string]struct{} {
	res := map[string]struct{}{}
	for _, mrn := range mrns {
		res[mrn] = struct{}{}
	}
	return res
}

func TestRequiredProviders(t *testing.T) {
	b := requiredBundle()

	t.Run("only the providers of the given policies and query packs", func(t *testing.T) {
		assert.Equal(t, []string{"network", "os"}, b.RequiredProviders(owners("linux-security", "linux-inventory")))
	})

	t.Run("a policy with several providers", func(t *testing.T) {
		assert.Equal(t, []string{"aws", "k8s"}, b.RequiredProviders(owners("eks-security")))
	})

	t.Run("a policy without provider requirements needs none", func(t *testing.T) {
		assert.Empty(t, b.RequiredProviders(owners("no-requirements", "other-requirement")))
	})

	// The reporting jobs of a resolved policy also report on checks and
	// queries. Those are not owners of a requirement.
	t.Run("an MRN that is no policy or query pack of the bundle needs none", func(t *testing.T) {
		assert.Empty(t, b.RequiredProviders(owners("root", "//some/queries/check")))
	})

	t.Run("no policy applies", func(t *testing.T) {
		assert.Empty(t, b.RequiredProviders(nil))
	})
}

func TestBundleRequirements(t *testing.T) {
	names := []string{}
	for _, r := range requiredBundle().requirements() {
		names = append(names, r.provider.Provider+" for "+r.owner)
	}
	assert.Equal(t, []string{
		"os for policy 'Linux'",
		"k8s for policy 'EKS'",
		"aws for policy 'EKS'",
		"azure for policy 'Azure'",
		"os for querypack 'Inventory'",
		"network for querypack 'Inventory'",
	}, names)
}

func TestEnsureProviderBinaries_InstallsNothingWithoutAutoUpdate(t *testing.T) {
	// The names are not providers. With auto-update this would fail.
	assert.NoError(t, EnsureProviderBinaries([]string{"not-a-provider"}, false))
	assert.NoError(t, EnsureProviderBinaries(nil, true))
}
