// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// GetPolicyFilters returned Mqueries before it returned PolicyFilters. Clients
// and services are updated at different times, and services cache the encoded
// response, so the two messages must read each other's bytes.
func TestPolicyFilters_WireCompatibleWithMqueries(t *testing.T) {
	filters := []*Mquery{
		{CodeId: "group", Mql: "asset.platform == \"azure\"", Checksum: "c1", Mrn: "//filter/group"},
		{CodeId: "query", Mql: "azure.subscription.tags != empty", Checksum: "c2", Mrn: "//filter/query"},
	}

	t.Run("a caller that expects Mqueries reads a PolicyFilters answer", func(t *testing.T) {
		data, err := (&PolicyFilters{
			Items:        filters,
			Dependencies: []*FilterDependency{{CodeId: "query", DependsOn: []string{"group"}}},
		}).MarshalVT()
		require.NoError(t, err)

		got := &Mqueries{}
		require.NoError(t, got.UnmarshalVT(data))
		require.Len(t, got.Items, 2)
		for i := range filters {
			assert.True(t, proto.Equal(filters[i], got.Items[i]), filters[i].CodeId)
		}

		// What it sends on must still be readable: the unknown field does not
		// break a second encoding.
		again, err := got.MarshalVT()
		require.NoError(t, err)
		require.NoError(t, (&Mqueries{}).UnmarshalVT(again))
	})

	t.Run("a caller that expects PolicyFilters reads an Mqueries answer", func(t *testing.T) {
		data, err := (&Mqueries{Items: filters}).MarshalVT()
		require.NoError(t, err)

		got := &PolicyFilters{}
		require.NoError(t, got.UnmarshalVT(data))
		require.Len(t, got.Items, 2)
		for i := range filters {
			assert.True(t, proto.Equal(filters[i], got.Items[i]), filters[i].CodeId)
		}
		assert.Empty(t, got.Dependencies, "an older answer has no dependencies: every filter is unconditional")
	})

	t.Run("without dependencies both messages encode to the same bytes", func(t *testing.T) {
		a, err := (&Mqueries{Items: filters}).MarshalVT()
		require.NoError(t, err)
		b, err := (&PolicyFilters{Items: filters}).MarshalVT()
		require.NoError(t, err)
		assert.Equal(t, a, b)
	})
}
