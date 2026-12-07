// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMissingProviders(t *testing.T) {
	reads := []providerRead{
		{provider: "os", mql: "users"},
		{provider: "network", mql: "dns"},
		{provider: "network", mql: "tls"},
	}

	t.Run("a provider that is read and not required is missing, with its first MQL", func(t *testing.T) {
		assert.Equal(t, []*MissingProvider{
			{Provider: "network", Mql: "dns"},
			{Provider: "os", Mql: "users"},
		}, missingProviders(reads, []string{"vsphere"}))
	})

	t.Run("nothing is missing when each provider that is read is required", func(t *testing.T) {
		assert.Empty(t, missingProviders(reads, []string{"network", "os"}))
	})
}

func TestUnusedProviders(t *testing.T) {
	reads := []providerRead{
		{provider: "os", mql: "users"},
	}

	t.Run("a required provider that no MQL reads is unused", func(t *testing.T) {
		assert.Equal(t, []string{"aws", "network"}, unusedProviders(reads, []string{"os", "network", "aws"}, nil))
	})

	t.Run("a policy without reads has no unused provider", func(t *testing.T) {
		assert.Empty(t, unusedProviders(nil, []string{"os"}, nil))
	})
}

func TestRequireMismatchOf_BuiltInProviders(t *testing.T) {
	reads := []providerRead{
		{provider: "core", mql: "asset.platform"},
		{provider: "os", mql: "users"},
	}
	builtIn := []string{"core"}

	t.Run("a built-in provider that is read needs no entry", func(t *testing.T) {
		policy := &Policy{Mrn: "p", Require: []*Requirement{{Provider: "os"}}}

		assert.Nil(t, requireMismatchOf(policy, reads, builtIn))
	})

	t.Run("an entry for a built-in provider is not unused", func(t *testing.T) {
		policy := &Policy{Mrn: "p", Require: []*Requirement{{Provider: "os"}, {Provider: "core"}}}

		assert.Nil(t, requireMismatchOf(policy, []providerRead{{provider: "os", mql: "users"}}, builtIn))
	})

	t.Run("a provider that is not built in must be required", func(t *testing.T) {
		policy := &Policy{Mrn: "p", Require: []*Requirement{{Provider: "os"}}}

		assert.Equal(t, &RequireMismatch{
			PolicyMrn: "p",
			Missing:   []*MissingProvider{{Provider: "core", Mql: "asset.platform"}},
		}, requireMismatchOf(policy, reads, nil))
	})
}

func TestRequiredProviderNames(t *testing.T) {
	assert.Equal(t, []string{"os", "aws"}, requiredProviderNames([]*Requirement{
		{Provider: "os"},
		{Id: "go.mondoo.com/mql/providers/aws"},
		{Version: "1.0.0"},
	}))
}

// requireMismatchesOf compares `require` with the providers that the compile
// of the bundle set on its MQL.
func requireMismatchesOf(t *testing.T, bundleYaml string) []*RequireMismatch {
	t.Helper()
	return compiledWithLinuxMock(t, bundleYaml).RequireMismatches()
}

// A bundle that was compiled before a query kept its providers has none. The
// rule then knows nothing, and it reports nothing: no missing provider, and
// no unused one.
func TestRequireMismatches_BundleWithoutProviders(t *testing.T) {
	bundle := &Bundle{
		Policies: []*Policy{{
			Mrn:     "//test.sth/policies/compiled-earlier",
			Require: []*Requirement{{Provider: "aws"}},
			Groups: []*PolicyGroup{{
				Checks: []*Mquery{{Mrn: "//test.sth/queries/sshd-is-installed", Mql: `service("sshd").installed`}},
			}},
		}},
	}

	assert.Empty(t, bundle.RequireMismatches())
}

const localPolicy = "//local.cnspec.io/run/local-execution/policies/"

func TestRequireMismatches(t *testing.T) {
	t.Run("an accurate list", func(t *testing.T) {
		assert.Empty(t, requireMismatchesOf(t, `
policies:
  - uid: accurate
    require:
      - provider: os
      - provider: network
    groups:
      - filters: asset.family.contains("unix")
        checks:
          - uid: sshd-is-installed
            mql: service("sshd").installed
          - uid: mondoo-has-mx
            mql: dns("mondoo.com").mx != empty
`))
	})

	t.Run("a provider that a check reads is missing", func(t *testing.T) {
		assert.Equal(t, []*RequireMismatch{{
			PolicyMrn: localPolicy + "missing-os",
			Missing:   []*MissingProvider{{Provider: "os", Mql: `service("sshd").installed`}},
		}}, requireMismatchesOf(t, `
policies:
  - uid: missing-os
    require:
      - provider: network
    groups:
      - filters: asset.family.contains("unix")
        checks:
          - uid: sshd-is-installed
            mql: service("sshd").installed
          - uid: mondoo-has-mx
            mql: dns("mondoo.com").mx != empty
`))
	})

	t.Run("a required provider that nothing reads is unused", func(t *testing.T) {
		assert.Equal(t, []*RequireMismatch{{
			PolicyMrn: localPolicy + "unused-network",
			Unused:    []string{"network"},
		}}, requireMismatchesOf(t, `
policies:
  - uid: unused-network
    require:
      - provider: os
      - provider: network
    groups:
      - filters: asset.family.contains("unix")
        checks:
          - uid: sshd-is-installed
            mql: service("sshd").installed
`))
	})

	t.Run("a policy without a list reads a provider", func(t *testing.T) {
		assert.Equal(t, []*RequireMismatch{{
			PolicyMrn: localPolicy + "no-require",
			Missing:   []*MissingProvider{{Provider: "os", Mql: `service("sshd").installed`}},
		}}, requireMismatchesOf(t, `
policies:
  - uid: no-require
    groups:
      - filters: asset.family.contains("unix")
        checks:
          - uid: sshd-is-installed
            mql: service("sshd").installed
`))
	})

	t.Run("a policy that reads only built-in resources", func(t *testing.T) {
		assert.Empty(t, requireMismatchesOf(t, `
policies:
  - uid: built-in-only
    require:
      - provider: os
    groups:
      - filters: asset.family.contains("unix")
        checks:
          - uid: asset-has-name
            mql: asset.name != ""
`))
	})

	t.Run("a provider that only the filter of a group reads", func(t *testing.T) {
		assert.Equal(t, []*RequireMismatch{{
			PolicyMrn: localPolicy + "group-filter",
			Missing:   []*MissingProvider{{Provider: "os", Mql: `service("sshd").installed`}},
		}}, requireMismatchesOf(t, `
policies:
  - uid: group-filter
    require:
      - provider: network
    groups:
      - filters: service("sshd").installed
        checks:
          - uid: mondoo-has-mx
            mql: dns("mondoo.com").mx != empty
`))
	})

	t.Run("a provider that only the filter of a check reads", func(t *testing.T) {
		assert.Equal(t, []*RequireMismatch{{
			PolicyMrn: localPolicy + "check-filter",
			Missing:   []*MissingProvider{{Provider: "os", Mql: `service("sshd").installed`}},
		}}, requireMismatchesOf(t, `
policies:
  - uid: check-filter
    require:
      - provider: network
    groups:
      - checks:
          - uid: mondoo-has-mx
            filters: service("sshd").installed
            mql: dns("mondoo.com").mx != empty
`))
	})

	t.Run("a provider that only a variant reads", func(t *testing.T) {
		assert.Equal(t, []*RequireMismatch{{
			PolicyMrn: localPolicy + "variant",
			Missing:   []*MissingProvider{{Provider: "network", Mql: `dns("mondoo.com").mx != empty`}},
		}}, requireMismatchesOf(t, `
policies:
  - uid: variant
    require:
      - provider: os
    groups:
      - checks:
          - uid: check-with-variants
queries:
  - uid: check-with-variants
    title: A check with two variants
    variants:
      - uid: variant-os
      - uid: variant-network
  - uid: variant-os
    filters: asset.family.contains("unix")
    mql: service("sshd").installed
  - uid: variant-network
    filters: asset.platform == "host"
    mql: dns("mondoo.com").mx != empty
`))
	})

	// The check compiles only with its property. The check reads the network
	// provider, and the property reads the os provider.
	t.Run("a provider that only a property reads, and a check with a property", func(t *testing.T) {
		assert.Equal(t, []*RequireMismatch{{
			PolicyMrn: localPolicy + "property",
			Missing: []*MissingProvider{
				{Provider: "network", Mql: `dns("mondoo.com").mx.length < props.limit`},
				{Provider: "os", Mql: `return users.length`},
			},
		}}, requireMismatchesOf(t, `
policies:
  - uid: property
    groups:
      - filters: asset.family.contains("unix")
        checks:
          - uid: mx-records-below-the-limit
            mql: dns("mondoo.com").mx.length < props.limit
            props:
              - uid: limit
                mql: return users.length
`))
	})

	// The asset resource is built in. The os provider adds the field purl.
	t.Run("a field that a provider adds to a built-in resource", func(t *testing.T) {
		assert.Equal(t, []*RequireMismatch{{
			PolicyMrn: localPolicy + "asset-purl",
			Missing:   []*MissingProvider{{Provider: "os", Mql: `asset.purl != empty`}},
		}}, requireMismatchesOf(t, `
policies:
  - uid: asset-purl
    groups:
      - filters: asset.family.contains("unix")
        checks:
          - uid: asset-has-purl
            mql: asset.purl != empty
`))
	})

	t.Run("a provider that only a risk factor reads", func(t *testing.T) {
		assert.Equal(t, []*RequireMismatch{{
			PolicyMrn: localPolicy + "risk-factor",
			Missing:   []*MissingProvider{{Provider: "os", Mql: `service("sshd").installed`}},
		}}, requireMismatchesOf(t, `
policies:
  - uid: risk-factor
    require:
      - provider: network
    groups:
      - filters: asset.family.contains("unix")
        checks:
          - uid: mondoo-has-mx
            mql: dns("mondoo.com").mx != empty
    risk_factors:
      - uid: sshd-installed
        magnitude: 0.5
        filters: asset.family.contains("unix")
        checks:
          - uid: sshd-is-installed
            mql: service("sshd").installed
`))
	})

	t.Run("a query pack", func(t *testing.T) {
		assert.Equal(t, []*RequireMismatch{{
			PolicyMrn: localPolicy + "pack",
			Missing:   []*MissingProvider{{Provider: "os", Mql: `users`}},
			Unused:    []string{"network"},
		}}, requireMismatchesOf(t, `
packs:
  - uid: pack
    require:
      - provider: network
    filters: asset.family.contains("unix")
    queries:
      - uid: all-users
        mql: users
`))
	})

	// The second policy changes a check of the first one. It reads nothing
	// itself, so it needs no provider.
	// The entry of the group has MQL of its own, and that MQL counts, not the
	// MQL of the query of the bundle.
	t.Run("a group entry that replaces the MQL of a query of the bundle", func(t *testing.T) {
		assert.Equal(t, []*RequireMismatch{{
			PolicyMrn: localPolicy + "replaces-the-mql",
			Missing:   []*MissingProvider{{Provider: "network", Mql: `dns("mondoo.com").mx != empty`}},
			Unused:    []string{"os"},
		}}, requireMismatchesOf(t, `
policies:
  - uid: replaces-the-mql
    require:
      - provider: os
    groups:
      - filters: asset.family.contains("unix")
        checks:
          - uid: the-check
            mql: dns("mondoo.com").mx != empty
queries:
  - uid: the-check
    mql: users.length > 0
`))
	})

	t.Run("a check that a policy only overrides belongs to the other policy", func(t *testing.T) {
		assert.Empty(t, requireMismatchesOf(t, `
policies:
  - uid: has-the-check
    require:
      - provider: os
    groups:
      - filters: asset.family.contains("unix")
        checks:
          - uid: sshd-is-installed
  - uid: overrides-the-check
    groups:
      - type: override
        filters: asset.family.contains("unix")
        checks:
          - uid: sshd-is-installed
            action: modify
            impact: 20
queries:
  - uid: sshd-is-installed
    mql: service("sshd").installed
`))
	})
}
