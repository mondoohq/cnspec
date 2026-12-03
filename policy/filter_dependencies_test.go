// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testFilter(codeIDs ...string) *Filters {
	res := &Filters{Items: map[string]*Mquery{}}
	for _, id := range codeIDs {
		res.Items[id] = &Mquery{CodeId: id, Mql: id}
	}
	return res
}

// filterDependencies returns, for each computed filter of the policy, the
// sorted code IDs of the filters it depends on.
func filterDependencies(t *testing.T, policyMrn string, policies ...*Policy) map[string][]string {
	t.Helper()
	b := &Bundle{Policies: policies}
	var computed *Filters
	for _, p := range policies {
		if p.Mrn == policyMrn {
			computed = p.ComputedFilters
		}
	}
	filters, err := b.AssetFiltersWithDependencies(context.Background(), computed)
	require.NoError(t, err)

	res := map[string][]string{}
	for _, f := range filters {
		deps := []string{}
		for k := range f.Filters.GetItems() {
			deps = append(deps, k)
		}
		sort.Strings(deps)
		res[f.CodeId] = deps
	}
	return res
}

func TestAssetFiltersWithDependencies(t *testing.T) {
	t.Run("the filter of a check or query depends on its group", func(t *testing.T) {
		p := &Policy{
			Mrn:             "p",
			ComputedFilters: testFilter("is-azure", "azure-tag", "azure-check", "no-group-filter"),
			Groups: []*PolicyGroup{
				{
					Filters: testFilter("is-azure"),
					Queries: []*Mquery{{Mrn: "q1", Filters: testFilter("azure-tag")}},
					Checks:  []*Mquery{{Mrn: "c1", Filters: testFilter("azure-check")}},
				},
				{Queries: []*Mquery{{Mrn: "q2", Filters: testFilter("no-group-filter")}}},
			},
		}

		assert.Equal(t, map[string][]string{
			"is-azure":        {},
			"azure-tag":       {"is-azure"},
			"azure-check":     {"is-azure"},
			"no-group-filter": {},
		}, filterDependencies(t, "p", p))

		// The policy's own filters stay as they were.
		assert.Empty(t, p.ComputedFilters.Items["azure-tag"].Filters.GetItems())
	})

	t.Run("a filter in two groups depends on both", func(t *testing.T) {
		p := &Policy{
			Mrn:             "p",
			ComputedFilters: testFilter("is-a", "is-b", "shared"),
			Groups: []*PolicyGroup{
				{Filters: testFilter("is-a"), Queries: []*Mquery{{Mrn: "q1", Filters: testFilter("shared")}}},
				{Filters: testFilter("is-b"), Queries: []*Mquery{{Mrn: "q2", Filters: testFilter("shared")}}},
			},
		}

		assert.Equal(t, []string{"is-a", "is-b"}, filterDependencies(t, "p", p)["shared"])
	})

	t.Run("a filter that is unconditional anywhere is unconditional", func(t *testing.T) {
		dependent := &PolicyGroup{Filters: testFilter("is-a"), Queries: []*Mquery{{Mrn: "q1", Filters: testFilter("shared")}}}
		for name, other := range map[string]*Policy{
			"group filter":             {Groups: []*PolicyGroup{{Filters: testFilter("shared")}}},
			"query without group":      {Groups: []*PolicyGroup{{Queries: []*Mquery{{Mrn: "q2", Filters: testFilter("shared")}}}}},
			"risk factor filter":       {RiskFactors: []*RiskFactor{{Filters: testFilter("shared")}}},
			"risk factor check filter": {RiskFactors: []*RiskFactor{{Checks: []*Mquery{{Filters: testFilter("shared")}}}}},
			"risk factor query filter": {RiskFactors: []*RiskFactor{{Queries: []*Mquery{{Filters: testFilter("shared")}}}}},
		} {
			top := &Policy{Mrn: "p", ComputedFilters: testFilter("is-a", "shared")}
			other.Mrn = "other"

			// in both orders: the unconditional use wins
			top.Groups = []*PolicyGroup{dependent}
			assert.Empty(t, filterDependencies(t, "p", top, other)["shared"], name)
			assert.Empty(t, filterDependencies(t, "p", other, top)["shared"], name)
		}
	})

	t.Run("the dependencies of a child policy are kept", func(t *testing.T) {
		child := &Policy{
			Mrn: "child",
			Groups: []*PolicyGroup{
				{Filters: testFilter("is-azure"), Queries: []*Mquery{{Mrn: "q1", Filters: testFilter("azure-tag")}}},
			},
		}
		space := &Policy{
			Mrn:             "space",
			ComputedFilters: testFilter("is-azure", "azure-tag"),
			Groups:          []*PolicyGroup{{Policies: []*PolicyRef{{Mrn: "child"}}}},
		}

		assert.Equal(t, []string{"is-azure"}, filterDependencies(t, "space", space, child)["azure-tag"])
	})

	t.Run("a filter is unconditional when a filter it depends on is not served", func(t *testing.T) {
		p := &Policy{
			Mrn:             "p",
			ComputedFilters: testFilter("azure-tag"),
			Groups: []*PolicyGroup{
				{Filters: testFilter("is-azure"), Queries: []*Mquery{{Mrn: "q1", Filters: testFilter("azure-tag")}}},
			},
		}

		assert.Empty(t, filterDependencies(t, "p", p)["azure-tag"])
	})

	t.Run("a query that the group references by MRN", func(t *testing.T) {
		p := &Policy{
			Mrn:             "p",
			ComputedFilters: testFilter("is-azure", "azure-tag", "variant-filter"),
			Groups: []*PolicyGroup{
				{Filters: testFilter("is-azure"), Queries: []*Mquery{{Mrn: "shared-query"}}},
			},
		}
		b := &Bundle{
			Policies: []*Policy{p},
			Queries: []*Mquery{
				{Mrn: "shared-query", Filters: testFilter("azure-tag"), Variants: []*ObjectRef{{Mrn: "variant"}}},
				{Mrn: "variant", Filters: testFilter("variant-filter")},
			},
		}

		filters, err := b.AssetFiltersWithDependencies(context.Background(), p.ComputedFilters)
		require.NoError(t, err)
		for _, f := range filters {
			if f.CodeId == "is-azure" {
				assert.Empty(t, f.Filters.GetItems())
				continue
			}
			assert.Contains(t, f.Filters.GetItems(), "is-azure", f.CodeId)
		}
	})
}
