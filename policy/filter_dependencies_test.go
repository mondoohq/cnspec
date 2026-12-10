// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql/checksums"
	"go.mondoo.com/mql/mqlc"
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
	filters := []*Mquery{}
	for _, f := range computed.GetItems() {
		filters = append(filters, f)
	}
	deps := b.AssetFilterDependencies(filters)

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

	// The same check, with the same filter, is in a unix group and in a
	// windows group:
	//
	//	groups:
	//	  - filters: asset.family.contains('unix')
	//	    checks:
	//	      - uid: sshd-01-unix
	//	        filters: package("openssh").installed
	//	  - filters: asset.family.contains('windows')
	//	    checks:
	//	      - uid: sshd-01-windows
	//	        filters: package("openssh").installed
	//
	// Both checks have one and the same filter. It depends on the unix filter
	// or the windows filter.
	t.Run("the same check filter in a unix group and a windows group depends on both", func(t *testing.T) {
		p := &Policy{
			Mrn:             "p",
			ComputedFilters: testFilter("is-unix", "is-windows", "openssh-installed"),
			Groups: []*PolicyGroup{
				{Filters: testFilter("is-unix"), Checks: []*Mquery{{Mrn: "sshd-01-unix", Filters: testFilter("openssh-installed")}}},
				{Filters: testFilter("is-windows"), Checks: []*Mquery{{Mrn: "sshd-01-windows", Filters: testFilter("openssh-installed")}}},
			},
		}

		assert.Equal(t, map[string][]string{"openssh-installed": {"is-unix", "is-windows"}},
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

	// Two levels only: the filter of a group is a root, also when it is the
	// filter of a check in another group. So no filter depends on a child.
	t.Run("a filter depends on roots only", func(t *testing.T) {
		outer := &PolicyGroup{Filters: testFilter("is-unix"), Checks: []*Mquery{{Mrn: "c1", Filters: testFilter("is-debian")}}}
		inner := &PolicyGroup{Filters: testFilter("is-debian"), Checks: []*Mquery{{Mrn: "c2", Filters: testFilter("has-apt")}}}

		for name, groups := range map[string][]*PolicyGroup{
			"the group of the root first":  {outer, inner},
			"the group of the child first": {inner, outer},
		} {
			p := &Policy{Mrn: "p", ComputedFilters: testFilter("is-unix", "is-debian", "has-apt"), Groups: groups}
			deps := filterDependenciesOf(t, &Bundle{Policies: []*Policy{p}}, p.ComputedFilters)

			// is-debian is a root, so it has no entry of its own.
			assert.Equal(t, map[string][]string{"has-apt": {"is-debian"}}, deps, name)
		}
	})

	// Each group filter is the check filter of the other group. A dependency
	// in both directions would be a cycle. A group filter is always a root,
	// so there is no dependency at all.
	t.Run("two groups that use each other's filter give no cycle", func(t *testing.T) {
		unixGroup := &PolicyGroup{Filters: testFilter("is-unix"), Checks: []*Mquery{{Mrn: "c1", Filters: testFilter("is-debian")}}}
		debianGroup := &PolicyGroup{Filters: testFilter("is-debian"), Checks: []*Mquery{{Mrn: "c2", Filters: testFilter("is-unix")}}}

		for name, groups := range map[string][]*PolicyGroup{
			"the unix group first":   {unixGroup, debianGroup},
			"the debian group first": {debianGroup, unixGroup},
		} {
			p := &Policy{Mrn: "p", ComputedFilters: testFilter("is-unix", "is-debian"), Groups: groups}
			deps := filterDependenciesOf(t, &Bundle{Policies: []*Policy{p}}, p.ComputedFilters)

			assert.Empty(t, deps, name)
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

	t.Run("no dependencies at all when a query cannot be looked up", func(t *testing.T) {
		// The variant is not in the bundle, so its filters are not known. A
		// filter that looks dependent could also be used there.
		p := &Policy{
			Mrn:             "p",
			ComputedFilters: testFilter("is-azure", "azure-tag", "other-tag"),
			Groups: []*PolicyGroup{
				{Filters: testFilter("is-azure"), Queries: []*Mquery{{Mrn: "q1", Filters: testFilter("other-tag")}}},
				{Filters: testFilter("is-azure"), Queries: []*Mquery{{
					Mrn: "q2", Filters: testFilter("azure-tag"), Variants: []*ObjectRef{{Mrn: "missing-variant"}},
				}}},
			},
		}

		assert.Empty(t, filterDependenciesOf(t, &Bundle{Policies: []*Policy{p}}, p.ComputedFilters))
	})

	t.Run("a group filter without a code ID gives no dependency", func(t *testing.T) {
		p := &Policy{
			Mrn:             "p",
			ComputedFilters: testFilter("azure-tag"),
			Groups: []*PolicyGroup{{
				Filters: &Filters{Items: map[string]*Mquery{"0": {Mql: "not compiled"}}},
				Queries: []*Mquery{{Mrn: "q1", Filters: testFilter("azure-tag")}},
			}},
		}

		assert.Empty(t, filterDependenciesOf(t, &Bundle{Policies: []*Policy{p}}, p.ComputedFilters))
	})
}

// linkedFilters returns a filters block in which the second filter depends on
// the first one.
func linkedFilters(first string, second string) *Filters {
	return &Filters{Items: map[string]*Mquery{
		first:  {CodeId: first, Uid: first},
		second: {CodeId: second, DependsOn: first},
	}}
}

func TestAssetFilterDependencies_DependsOn(t *testing.T) {
	t.Run("a group filter depends on the filter of the block that it names", func(t *testing.T) {
		p := &Policy{
			Mrn:             "p",
			ComputedFilters: testFilter("is-tf", "tf-resource"),
			Groups:          []*PolicyGroup{{Filters: linkedFilters("is-tf", "tf-resource")}},
		}

		assert.Equal(t, map[string][]string{"tf-resource": {"is-tf"}},
			filterDependenciesOf(t, &Bundle{Policies: []*Policy{p}}, p.ComputedFilters))
	})

	t.Run("a check filter depends on the filter of its block, which depends on the group", func(t *testing.T) {
		p := &Policy{
			Mrn:             "p",
			ComputedFilters: testFilter("is-unix", "is-tf", "tf-resource", "plain"),
			Groups: []*PolicyGroup{{
				Filters: testFilter("is-unix"),
				Checks: []*Mquery{
					{Mrn: "c1", Filters: linkedFilters("is-tf", "tf-resource")},
					{Mrn: "c2", Filters: testFilter("plain")},
				},
			}},
		}

		assert.Equal(t, map[string][]string{
			"is-tf":       {"is-unix"},
			"tf-resource": {"is-tf"},
			"plain":       {"is-unix"},
		}, filterDependenciesOf(t, &Bundle{Policies: []*Policy{p}}, p.ComputedFilters))
	})

	t.Run("a depends_on that names no filter of the block has no effect", func(t *testing.T) {
		p := &Policy{
			Mrn:             "p",
			ComputedFilters: testFilter("is-unix", "unknown"),
			Groups: []*PolicyGroup{{
				Filters: testFilter("is-unix"),
				Checks: []*Mquery{{Mrn: "c1", Filters: &Filters{Items: map[string]*Mquery{
					"unknown": {CodeId: "unknown", DependsOn: "nothing"},
				}}}},
			}},
		}

		assert.Equal(t, map[string][]string{"unknown": {"is-unix"}},
			filterDependenciesOf(t, &Bundle{Policies: []*Policy{p}}, p.ComputedFilters))
	})
}

// The filter that another filter depends on does not match the block by
// itself. The other filter matches only together with it.
func TestFiltersSupports_DependsOn(t *testing.T) {
	block := linkedFilters("is-tf", "tf-resource")
	block.Items["plain"] = &Mquery{CodeId: "plain"}

	assert.True(t, block.Supports(map[string]struct{}{"is-tf": {}, "tf-resource": {}}))
	assert.True(t, block.Supports(map[string]struct{}{"plain": {}}))
	assert.False(t, block.Supports(map[string]struct{}{"is-tf": {}}))
	assert.False(t, block.Supports(map[string]struct{}{"tf-resource": {}}))
}

func TestFiltersChecksum_DependsOn(t *testing.T) {
	plain := &Filters{Items: map[string]*Mquery{
		"a": {CodeId: "a", Checksum: "a"},
		"b": {CodeId: "b", Checksum: "b"},
	}}
	linked := &Filters{Items: map[string]*Mquery{
		"a": {CodeId: "a", Checksum: "a", Uid: "a"},
		"b": {CodeId: "b", Checksum: "b", DependsOn: "a"},
	}}

	plainChecksum, err := plain.ComputeChecksum(checksums.New, "", mqlc.CompilerConfig{})
	require.NoError(t, err)
	linkedChecksum, err := linked.ComputeChecksum(checksums.New, "", mqlc.CompilerConfig{})
	require.NoError(t, err)

	assert.NotEqual(t, plainChecksum, linkedChecksum)
}

// The computed filters of a policy merge its blocks. The first check of the
// resolver on them ignores the links, so a filter that another depends on is
// enough there.
func TestFiltersAnyMatched_IgnoresLinks(t *testing.T) {
	merged := linkedFilters("is-tf", "tf-resource")

	assert.True(t, merged.anyMatched(map[string]struct{}{"is-tf": {}}))
	assert.False(t, merged.Supports(map[string]struct{}{"is-tf": {}}))
}
