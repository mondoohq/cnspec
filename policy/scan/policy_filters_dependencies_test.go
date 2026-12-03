// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

// The server switches PolicyFiltersV2 on for a scope. Without the feature a
// scan evaluates every filter, also when the answer carries dependencies.
func TestMatchingFilters_FeatureGate(t *testing.T) {
	// The query's filter is true, but its group's filter is not.
	filters := func() *policy.PolicyFilters {
		return &policy.PolicyFilters{
			Items: []*policy.Mquery{
				{CodeId: "group-does-not-match", Mql: "1 == 2"},
				{CodeId: "query-in-that-group", Mql: "2 == 2"},
				{CodeId: "other-group-matches", Mql: "3 == 3"},
			},
			Dependencies: []*policy.FilterDependency{{CodeId: "query-in-that-group", DependsOn: []string{"group-does-not-match"}}},
		}
	}
	matched := func(t *testing.T, features mql.Features) []string {
		t.Helper()
		s := &localAssetScanner{
			Runtime: testutils.LinuxMock(),
			job:     &AssetJob{Ctx: mql.SetFeatures(context.Background(), features)},
		}
		got, err := s.matchingFilters(filters(), 5*time.Second)
		require.NoError(t, err)

		res := []string{}
		for _, m := range got {
			res = append(res, m.CodeId)
		}
		sort.Strings(res)
		return res
	}

	t.Run("without the feature every filter runs", func(t *testing.T) {
		assert.Equal(t, []string{"other-group-matches", "query-in-that-group"}, matched(t, mql.DefaultFeatures))
	})

	t.Run("with the feature a filter whose group did not match is skipped", func(t *testing.T) {
		features := append(mql.Features{}, mql.DefaultFeatures...)
		features = append(features, byte(mql.PolicyFiltersV2))
		assert.Equal(t, []string{"other-group-matches"}, matched(t, features))
	})

	t.Run("the feature is off by default", func(t *testing.T) {
		assert.False(t, mql.DefaultFeatures.IsActive(mql.PolicyFiltersV2))
	})
}
