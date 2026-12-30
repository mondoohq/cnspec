// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The tests here give each object its providers by hand, as the compile of a
// bundle sets them. TestRequireMismatches has the same cases from YAML,
// through a real compile.

func TestReadsOfMql(t *testing.T) {
	t.Run("one read for each provider", func(t *testing.T) {
		assert.Equal(t, []providerRead{
			{provider: "core", mql: "asset.purl"},
			{provider: "os", mql: "asset.purl"},
		}, readsOfMql([]string{"core", "os"}, "asset.purl"))
	})

	t.Run("MQL without providers reads nothing", func(t *testing.T) {
		assert.Empty(t, readsOfMql(nil, "1 == 1"))
	})

	// An override that only changes the impact of a check has the providers
	// of that check and no MQL.
	t.Run("an object without MQL reads nothing, also with providers", func(t *testing.T) {
		assert.Empty(t, readsOfMql([]string{"os"}, ""))
	})
}

func TestProviderReads_OfProps(t *testing.T) {
	reads := providerReads{}

	assert.Equal(t, []providerRead{
		{provider: "os", mql: "return users.length"},
		{provider: "network", mql: "return dns.mx.length"},
	}, reads.ofProps([]*Property{
		{Mql: "return users.length", Providers: []string{"os"}},
		{Mql: "return 1"},
		{Mql: "return dns.mx.length", Providers: []string{"network"}},
	}))
	assert.Empty(t, reads.ofProps(nil))
}

func TestProviderReads_OfFilters(t *testing.T) {
	reads := providerReads{}

	// The items are a map. The reads are in the order of the code IDs, so
	// that the first MQL of a finding is the same in every run.
	t.Run("the reads of each filter, in the order of the code IDs", func(t *testing.T) {
		assert.Equal(t, []providerRead{
			{provider: "os", mql: "users != empty"},
			{provider: "os", mql: "services != empty"},
			{provider: "network", mql: "dns.mx != empty"},
		}, reads.ofFilters(&Filters{Items: map[string]*Mquery{
			"code-id-c": {Mql: "dns.mx != empty", Providers: []string{"network"}},
			"code-id-a": {Mql: "users != empty", Providers: []string{"os"}},
			"code-id-b": {Mql: "services != empty", Providers: []string{"os"}},
		}}))
	})

	t.Run("no filters", func(t *testing.T) {
		assert.Empty(t, reads.ofFilters(nil))
	})
}

func TestProviderReads_OfQuery(t *testing.T) {
	t.Run("the filters, the properties and the MQL of a query, in that order", func(t *testing.T) {
		query := &Mquery{
			Mql:       "users.length < props.limit",
			Providers: []string{"os"},
			Filters: &Filters{Items: map[string]*Mquery{
				"filter": {Mql: "dns.mx != empty", Providers: []string{"network"}},
			}},
			Props: []*Property{{Mql: "return aws.account.id", Providers: []string{"aws"}}},
		}

		assert.Equal(t, []providerRead{
			{provider: "network", mql: "dns.mx != empty"},
			{provider: "aws", mql: "return aws.account.id"},
			{provider: "os", mql: "users.length < props.limit"},
		}, providerReads{}.ofQuery(query))
	})

	t.Run("a query with variants reads what its variants read, with their filters", func(t *testing.T) {
		reads := providerReads{queries: map[string]*Mquery{
			"variant-os": {
				Mql:       "users != empty",
				Providers: []string{"os"},
				Filters: &Filters{Items: map[string]*Mquery{
					"filter": {Mql: "terraform.plan != empty", Providers: []string{"terraform"}},
				}},
			},
			"variant-network": {Mql: "dns.mx != empty", Providers: []string{"network"}},
		}}
		query := &Mquery{Variants: []*ObjectRef{{Mrn: "variant-os"}, {Mrn: "variant-network"}}}

		assert.Equal(t, []providerRead{
			{provider: "terraform", mql: "terraform.plan != empty"},
			{provider: "os", mql: "users != empty"},
			{provider: "network", mql: "dns.mx != empty"},
		}, reads.ofQuery(query))
	})

	t.Run("a variant of a variant", func(t *testing.T) {
		reads := providerReads{queries: map[string]*Mquery{
			"variant":            {Variants: []*ObjectRef{{Mrn: "variant-of-variant"}}},
			"variant-of-variant": {Mql: "users != empty", Providers: []string{"os"}},
		}}

		assert.Equal(t, []providerRead{
			{provider: "os", mql: "users != empty"},
		}, reads.ofQuery(&Mquery{Variants: []*ObjectRef{{Mrn: "variant"}}}))
	})

	t.Run("a variant that is not in the bundle reads nothing", func(t *testing.T) {
		assert.Empty(t, providerReads{}.ofQuery(&Mquery{Variants: []*ObjectRef{{Mrn: "not-in-the-bundle"}}}))
	})
}

func TestProviderReads_OfGroupEntry(t *testing.T) {
	reads := providerReads{queries: map[string]*Mquery{
		"the-check": {Mrn: "the-check", Mql: "users != empty", Providers: []string{"os"}},
	}}

	t.Run("an entry that refers to a query of the bundle reads what that query reads", func(t *testing.T) {
		assert.Equal(t, []providerRead{
			{provider: "os", mql: "users != empty"},
		}, reads.ofGroupEntry(&Mquery{Mrn: "the-check"}, GroupType_CHAPTER))
	})

	t.Run("an entry that defines the query itself", func(t *testing.T) {
		entry := &Mquery{Mrn: "own-check", Mql: "dns.mx != empty", Providers: []string{"network"}}

		assert.Equal(t, []providerRead{
			{provider: "network", mql: "dns.mx != empty"},
		}, reads.ofGroupEntry(entry, GroupType_CHAPTER))
	})

	// The entry has MQL of its own, so it does not take the MQL or the
	// providers of the query of the bundle.
	t.Run("an entry that replaces the MQL of a query of the bundle", func(t *testing.T) {
		entry := &Mquery{Mrn: "the-check", Mql: "dns.mx != empty", Providers: []string{"network"}}

		assert.Equal(t, []providerRead{
			{provider: "network", mql: "dns.mx != empty"},
		}, reads.ofGroupEntry(entry, GroupType_CHAPTER))
	})

	// The check belongs to the policy that defines it. The compile gives the
	// override the providers of that check.
	t.Run("an override without MQL reads nothing", func(t *testing.T) {
		entry := &Mquery{Mrn: "the-check", Action: Action_MODIFY, Providers: []string{"os"}}

		assert.Empty(t, reads.ofGroupEntry(entry, GroupType_OVERRIDE))
	})

	t.Run("an override with MQL of its own reads what that MQL reads", func(t *testing.T) {
		entry := &Mquery{Mrn: "the-check", Action: Action_MODIFY, Mql: "dns.mx != empty", Providers: []string{"network"}}

		assert.Equal(t, []providerRead{
			{provider: "network", mql: "dns.mx != empty"},
		}, reads.ofGroupEntry(entry, GroupType_OVERRIDE))
	})
}

func TestProviderReads_OfGroup(t *testing.T) {
	group := &PolicyGroup{
		Filters: &Filters{Items: map[string]*Mquery{
			"filter": {Mql: "terraform.plan != empty", Providers: []string{"terraform"}},
		}},
		Checks:  []*Mquery{{Mrn: "check", Mql: "users != empty", Providers: []string{"os"}}},
		Queries: []*Mquery{{Mrn: "data-query", Mql: "dns.mx", Providers: []string{"network"}}},
	}

	assert.Equal(t, []providerRead{
		{provider: "terraform", mql: "terraform.plan != empty"},
		{provider: "os", mql: "users != empty"},
		{provider: "network", mql: "dns.mx"},
	}, providerReads{}.ofGroup(group))
}

func TestProviderReads_OfRiskFactor(t *testing.T) {
	risk := &RiskFactor{
		Filters: &Filters{Items: map[string]*Mquery{
			"filter": {Mql: "terraform.plan != empty", Providers: []string{"terraform"}},
		}},
		Checks: []*Mquery{{
			Mql:       "users != empty",
			Providers: []string{"os"},
			Filters: &Filters{Items: map[string]*Mquery{
				"filter": {Mql: "aws.account.id != empty", Providers: []string{"aws"}},
			}},
		}},
		Queries: []*Mquery{{Mql: "dns.mx", Providers: []string{"network"}}},
	}

	assert.Equal(t, []providerRead{
		{provider: "terraform", mql: "terraform.plan != empty"},
		{provider: "aws", mql: "aws.account.id != empty"},
		{provider: "os", mql: "users != empty"},
		{provider: "network", mql: "dns.mx"},
	}, providerReads{}.ofRiskFactor(risk))
}

func TestProviderReads_OfPolicy(t *testing.T) {
	policy := &Policy{
		Props: []*Property{{Mql: "return aws.account.id", Providers: []string{"aws"}}},
		Groups: []*PolicyGroup{
			{Checks: []*Mquery{{Mrn: "check", Mql: "users != empty", Providers: []string{"os"}}}},
			{Queries: []*Mquery{{Mrn: "data-query", Mql: "dns.mx", Providers: []string{"network"}}}},
		},
		RiskFactors: []*RiskFactor{
			{Checks: []*Mquery{{Mql: "terraform.plan != empty", Providers: []string{"terraform"}}}},
		},
	}

	t.Run("the properties, each group and each risk factor of a policy, in that order", func(t *testing.T) {
		assert.Equal(t, []providerRead{
			{provider: "aws", mql: "return aws.account.id"},
			{provider: "os", mql: "users != empty"},
			{provider: "network", mql: "dns.mx"},
			{provider: "terraform", mql: "terraform.plan != empty"},
		}, providerReads{}.ofPolicy(policy))
	})

	t.Run("a policy without content reads nothing", func(t *testing.T) {
		assert.Empty(t, providerReads{}.ofPolicy(&Policy{}))
	})
}

// A query that takes its MQL from a base takes what the compile derived from
// that MQL with it: the code ID, the type and the providers.
func TestMquery_AddBase_Providers(t *testing.T) {
	base := &Mquery{Mql: "users != empty", CodeId: "code-id", Type: "\x04", Providers: []string{"os"}}

	t.Run("a query without MQL takes the providers of the base", func(t *testing.T) {
		assert.Equal(t, []string{"os"}, (&Mquery{Mrn: "the-check"}).Merge(base).Providers)
	})

	t.Run("a query with MQL of its own keeps its own providers", func(t *testing.T) {
		query := &Mquery{Mrn: "the-check", Mql: "dns.mx != empty", Providers: []string{"network"}}

		assert.Equal(t, []string{"network"}, query.Merge(base).Providers)
	})
}
