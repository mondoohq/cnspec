// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package executor

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

// matchedCodeIDs runs a GetPolicyFiltersV2 response (filter code ID -> MQL, and
// dependent filter code ID -> the code IDs it depends on) and returns the code
// IDs of the filters that matched.
func matchedCodeIDs(t *testing.T, mql map[string]string, dependsOn map[string][]string) []string {
	t.Helper()
	filters := &policy.GetPolicyFiltersV2Resp{}
	for codeID, m := range mql {
		filters.Filters = append(filters.Filters, &policy.Mquery{CodeId: codeID, Mql: m})
	}
	for codeID, deps := range dependsOn {
		filters.Dependencies = append(filters.Dependencies, &policy.FilterDependency{CodeId: codeID, DependsOn: deps})
	}

	matched, errs := ExecuteFilterQueriesWithDependencies(context.Background(), testutils.LinuxMock(), filters, 5*time.Second)
	require.Empty(t, errs)

	res := []string{}
	for _, m := range matched {
		res = append(res, m.CodeId)
	}
	sort.Strings(res)
	return res
}

func TestExecuteFilterQueriesWithDependencies(t *testing.T) {
	t.Run("a dependent filter runs only when a filter it depends on matched", func(t *testing.T) {
		assert.Equal(t, []string{"group-matches", "query-in-matching-group"}, matchedCodeIDs(t,
			map[string]string{
				"group-matches":           "1 == 1",
				"group-does-not-match":    "1 == 2",
				"query-in-matching-group": "2 == 2",
				// This filter is true, but its group does not match, so it does not run.
				"query-in-other-group": "3 == 3",
			},
			map[string][]string{
				"query-in-matching-group": {"group-matches"},
				"query-in-other-group":    {"group-does-not-match"},
			},
		))
	})

	t.Run("a dependent filter still has to match itself", func(t *testing.T) {
		assert.Equal(t, []string{"group-matches"}, matchedCodeIDs(t,
			map[string]string{"group-matches": "1 == 1", "query-in-matching-group": "2 == 3"},
			map[string][]string{"query-in-matching-group": {"group-matches"}},
		))
	})

	t.Run("one matching filter of several is enough", func(t *testing.T) {
		assert.Equal(t, []string{"group-matches", "query-in-both-groups"}, matchedCodeIDs(t,
			map[string]string{"group-matches": "1 == 1", "group-does-not-match": "1 == 2", "query-in-both-groups": "2 == 2"},
			map[string][]string{"query-in-both-groups": {"group-does-not-match", "group-matches"}},
		))
	})

	// The filter of a check that is in a unix group and in a windows group
	// depends on the unix filter or the windows filter. The asset is Linux.
	t.Run("a check filter of a unix group and a windows group runs on a unix asset", func(t *testing.T) {
		assert.Equal(t, []string{"is-unix", "openssh-installed"}, matchedCodeIDs(t,
			map[string]string{
				"is-unix":           "asset.family.contains('unix')",
				"is-windows":        "asset.family.contains('windows')",
				"openssh-installed": "asset.platform != ''",
			},
			map[string][]string{"openssh-installed": {"is-unix", "is-windows"}},
		))
	})

	t.Run("a check filter of a windows group and a macos group does not run on a unix asset", func(t *testing.T) {
		assert.Equal(t, []string{"other-matches"}, matchedCodeIDs(t,
			map[string]string{
				"other-matches":     "1 == 1",
				"is-windows":        "asset.family.contains('windows')",
				"is-macos":          "asset.platform == 'macos'",
				"openssh-installed": "asset.platform != ''",
			},
			map[string][]string{"openssh-installed": {"is-macos", "is-windows"}},
		))
	})

	// A group, a group of a nested policy in it, and a check in that group:
	// three filters, each one under the one before. The asset is Linux.
	t.Run("three levels run on an asset that matches each of them", func(t *testing.T) {
		assert.Equal(t, []string{"has-platform", "is-linux", "is-unix"}, matchedCodeIDs(t,
			map[string]string{
				"is-unix":      "asset.family.contains('unix')",
				"is-linux":     "asset.family.contains('linux')",
				"has-platform": "asset.platform != ''",
			},
			map[string][]string{"is-linux": {"is-unix"}, "has-platform": {"is-linux"}},
		))
	})

	// The filter of the third level is true, but the second level does not
	// match, so it does not run.
	t.Run("the third level does not run when the second level does not match", func(t *testing.T) {
		assert.Equal(t, []string{"is-unix"}, matchedCodeIDs(t,
			map[string]string{
				"is-unix":      "asset.family.contains('unix')",
				"is-windows":   "asset.family.contains('windows')",
				"has-platform": "asset.platform != ''",
			},
			map[string][]string{"is-windows": {"is-unix"}, "has-platform": {"is-windows"}},
		))
	})

	// A group filter that did not match, for any reason, cannot make its
	// group match in the resolver. So its dependent filters do not run.
	t.Run("a dependent filter does not run when a filter it depends on does not compile", func(t *testing.T) {
		assert.Equal(t, []string{"other-matches"}, matchedCodeIDs(t,
			map[string]string{"other-matches": "1 == 1", "group-does-not-compile": "thisresourcedoesnotexist.field == 1", "query": "2 == 2"},
			map[string][]string{"query": {"group-does-not-compile"}},
		))
	})

	t.Run("a dependent filter does not run when a filter it depends on is not in the list", func(t *testing.T) {
		assert.Equal(t, []string{"other-matches"}, matchedCodeIDs(t,
			map[string]string{"other-matches": "1 == 1", "query": "2 == 2"},
			map[string][]string{"query": {"not-in-the-list"}},
		))
	})

	// The group did not match, so its check filter has no effect. It does not
	// run, also when no other filter matched.
	t.Run("a dependent filter does not run when no filter matched at all", func(t *testing.T) {
		assert.Empty(t, matchedCodeIDs(t,
			map[string]string{"group-does-not-match": "1 == 2", "query-in-that-group": "2 == 2"},
			map[string][]string{"query-in-that-group": {"group-does-not-match"}},
		))
	})

	t.Run("without dependencies every filter runs", func(t *testing.T) {
		assert.Equal(t, []string{"a", "c"}, matchedCodeIDs(t,
			map[string]string{"a": "1 == 1", "b": "1 == 2", "c": "2 == 2"},
			nil,
		))
	})

	// A service that has no dependencies for a policy answers with the
	// filters only. The scan then has what a scan without the feature has:
	// the matched filters of ExecuteFilterQueries.
	t.Run("without dependencies the result is the result of ExecuteFilterQueries", func(t *testing.T) {
		isUnix := &policy.Mquery{CodeId: "is-unix", Mql: "asset.family.contains('unix')"}
		isWindows := &policy.Mquery{CodeId: "is-windows", Mql: "asset.family.contains('windows')"}
		hasPlatform := &policy.Mquery{CodeId: "has-platform", Mql: "asset.platform != ''"}
		neverTrue := &policy.Mquery{CodeId: "never-true", Mql: "1 == 2"}
		filters := []*policy.Mquery{isUnix, isWindows, hasPlatform, neverTrue}

		withoutFeature, errs := ExecuteFilterQueries(context.Background(), testutils.LinuxMock(), filters, 5*time.Second)
		require.Empty(t, errs)
		assert.ElementsMatch(t, []*policy.Mquery{isUnix, hasPlatform}, withoutFeature)

		withFeature, errs := ExecuteFilterQueriesWithDependencies(context.Background(), testutils.LinuxMock(),
			&policy.GetPolicyFiltersV2Resp{Filters: filters}, 5*time.Second)
		require.Empty(t, errs)
		assert.ElementsMatch(t, []*policy.Mquery{isUnix, hasPlatform}, withFeature)
	})

	t.Run("the matched filters are the ones the server sent, unchanged", func(t *testing.T) {
		// The client sends them back for the resolution.
		sent := &policy.Mquery{CodeId: "query", Mql: "2 == 2", Checksum: "sent-checksum"}
		matched, errs := ExecuteFilterQueriesWithDependencies(context.Background(), testutils.LinuxMock(),
			&policy.GetPolicyFiltersV2Resp{
				Filters:      []*policy.Mquery{{CodeId: "group", Mql: "1 == 1"}, sent},
				Dependencies: []*policy.FilterDependency{{CodeId: "query", DependsOn: []string{"group"}}},
			},
			5*time.Second)
		require.Empty(t, errs)
		require.Len(t, matched, 2)
		assert.Contains(t, matched, sent)
		assert.Nil(t, sent.Filters)
		assert.Equal(t, "sent-checksum", sent.Checksum)
	})
}
