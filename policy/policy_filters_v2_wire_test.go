// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The filters of a GetPolicyFiltersV2Resp have the field number of
// Mqueries.items. A service keeps one stored response and answers
// GetPolicyFilters and GetPolicyFiltersV2 with it, so the two messages must
// stay readable from the same bytes.
func TestGetPolicyFiltersV2Resp_IsAlsoAnMqueries(t *testing.T) {
	t.Run("a reader of Mqueries gets the filters, and not the dependencies as filters", func(t *testing.T) {
		raw, err := (&GetPolicyFiltersV2Resp{
			Filters: []*Mquery{
				{CodeId: "is-unix", Mql: `asset.family.contains("unix")`, Providers: []string{"core"}},
				{CodeId: "has-sshd", Mql: `package("openssh").installed`, Providers: []string{"os"}},
			},
			Dependencies: []*FilterDependency{{CodeId: "has-sshd", DependsOn: []string{"is-unix"}}},
		}).MarshalVT()
		require.NoError(t, err)

		read := &Mqueries{}
		require.NoError(t, read.UnmarshalVT(raw))

		require.Len(t, read.Items, 2)
		assert.Equal(t, "is-unix", read.Items[0].CodeId)
		assert.Equal(t, `asset.family.contains("unix")`, read.Items[0].Mql)
		assert.Equal(t, []string{"core"}, read.Items[0].Providers)
		assert.Equal(t, "has-sshd", read.Items[1].CodeId)
		assert.Equal(t, `package("openssh").installed`, read.Items[1].Mql)
		assert.Equal(t, []string{"os"}, read.Items[1].Providers)
	})

	t.Run("without dependencies the bytes are the bytes of an Mqueries", func(t *testing.T) {
		asV2, err := (&GetPolicyFiltersV2Resp{Filters: []*Mquery{{CodeId: "is-unix", Mql: `asset.family.contains("unix")`}}}).MarshalVT()
		require.NoError(t, err)
		asV1, err := (&Mqueries{Items: []*Mquery{{CodeId: "is-unix", Mql: `asset.family.contains("unix")`}}}).MarshalVT()
		require.NoError(t, err)

		assert.Equal(t, asV1, asV2)
	})

	t.Run("a reader of the V2 response gets the items of an Mqueries, and no dependencies", func(t *testing.T) {
		raw, err := (&Mqueries{Items: []*Mquery{{CodeId: "is-unix", Mql: `asset.family.contains("unix")`}}}).MarshalVT()
		require.NoError(t, err)

		read := &GetPolicyFiltersV2Resp{}
		require.NoError(t, read.UnmarshalVT(raw))

		require.Len(t, read.Filters, 1)
		assert.Equal(t, "is-unix", read.Filters[0].CodeId)
		assert.Empty(t, read.Dependencies)
	})
}
