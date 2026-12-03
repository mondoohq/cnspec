// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"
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

// filterDependenciesOf returns, for each dependent computed filter of the
// policy, the code IDs of the filters it depends on.
func filterDependenciesOf(t *testing.T, b *Bundle, computed *Filters) map[string][]string {
	t.Helper()
	deps, err := b.AssetFilterDependencies(context.Background(), computed)
	require.NoError(t, err)

	res := map[string][]string{}
	for _, d := range deps {
		res[d.CodeId] = d.DependsOn
	}
	return res
}

func TestAssetFilterDependencies(t *testing.T) {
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
			"azure-tag":   {"is-azure"},
			"azure-check": {"is-azure"},
		}, filterDependenciesOf(t, &Bundle{Policies: []*Policy{p}}, p.ComputedFilters))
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

		assert.Equal(t, map[string][]string{"shared": {"is-a", "is-b"}},
			filterDependenciesOf(t, &Bundle{Policies: []*Policy{p}}, p.ComputedFilters))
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
			assert.Empty(t, filterDependenciesOf(t, &Bundle{Policies: []*Policy{top, other}}, top.ComputedFilters), name)
			assert.Empty(t, filterDependenciesOf(t, &Bundle{Policies: []*Policy{other, top}}, top.ComputedFilters), name)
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

		assert.Equal(t, map[string][]string{"azure-tag": {"is-azure"}},
			filterDependenciesOf(t, &Bundle{Policies: []*Policy{space, child}}, space.ComputedFilters))
	})

	t.Run("a filter is unconditional when a filter it depends on is not served", func(t *testing.T) {
		p := &Policy{
			Mrn:             "p",
			ComputedFilters: testFilter("azure-tag"),
			Groups: []*PolicyGroup{
				{Filters: testFilter("is-azure"), Queries: []*Mquery{{Mrn: "q1", Filters: testFilter("azure-tag")}}},
			},
		}

		assert.Empty(t, filterDependenciesOf(t, &Bundle{Policies: []*Policy{p}}, p.ComputedFilters))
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

		assert.Equal(t, map[string][]string{
			"azure-tag":      {"is-azure"},
			"variant-filter": {"is-azure"},
		}, filterDependenciesOf(t, b, p.ComputedFilters))
	})
}
