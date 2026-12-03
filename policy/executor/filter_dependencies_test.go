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

// matchedCodeIDs runs a GetAssetFilters response (filter code ID -> MQL, and
// dependent filter code ID -> the code IDs it depends on) and returns the code
// IDs of the filters that matched.
func matchedCodeIDs(t *testing.T, mql map[string]string, dependsOn map[string][]string) []string {
	t.Helper()
	filters := []*policy.Mquery{}
	for codeID, m := range mql {
		filters = append(filters, &policy.Mquery{CodeId: codeID, Mql: m})
	}
	dependencies := []*policy.FilterDependency{}
	for codeID, deps := range dependsOn {
		dependencies = append(dependencies, &policy.FilterDependency{CodeId: codeID, DependsOn: deps})
	}

	matched, errs := ExecuteFilterQueriesWithDependencies(context.Background(), testutils.LinuxMock(), filters, dependencies, 5*time.Second)
	require.Empty(t, errs)

	res := []string{}
	for _, m := range matched {
		res = append(res, m.CodeId)
	}
	sort.Strings(res)
	return res
}

func TestExecuteFilterQueries_Dependencies(t *testing.T) {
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

	// A dependent filter is skipped only when it is certain that it does not
	// matter. In every other case it runs.
	t.Run("a dependent filter runs when a filter it depends on does not compile", func(t *testing.T) {
		assert.Equal(t, []string{"query"}, matchedCodeIDs(t,
			map[string]string{"group-does-not-compile": "thisresourcedoesnotexist.field == 1", "query": "2 == 2"},
			map[string][]string{"query": {"group-does-not-compile"}},
		))
	})

	t.Run("a dependent filter runs when a filter it depends on is not in the list", func(t *testing.T) {
		assert.Equal(t, []string{"query"}, matchedCodeIDs(t,
			map[string]string{"query": "2 == 2"},
			map[string][]string{"query": {"not-in-the-list"}},
		))
	})

	t.Run("a dependent filter runs when one of its dependencies is unknown and the other is false", func(t *testing.T) {
		assert.Equal(t, []string{"query"}, matchedCodeIDs(t,
			map[string]string{"group-does-not-match": "1 == 2", "query": "2 == 2"},
			map[string][]string{"query": {"group-does-not-match", "not-in-the-list"}},
		))
	})

	t.Run("without dependencies every filter runs", func(t *testing.T) {
		assert.Equal(t, []string{"a", "c"}, matchedCodeIDs(t,
			map[string]string{"a": "1 == 1", "b": "1 == 2", "c": "2 == 2"},
			nil,
		))
	})

	t.Run("the matched filters are the ones the server sent, unchanged", func(t *testing.T) {
		// The client sends them back for the resolution.
		sent := &policy.Mquery{CodeId: "query", Mql: "2 == 2", Checksum: "sent-checksum"}
		matched, errs := ExecuteFilterQueriesWithDependencies(context.Background(), testutils.LinuxMock(),
			[]*policy.Mquery{{CodeId: "group", Mql: "1 == 1"}, sent},
			[]*policy.FilterDependency{{CodeId: "query", DependsOn: []string{"group"}}},
			5*time.Second)
		require.Empty(t, errs)
		require.Len(t, matched, 2)
		assert.Contains(t, matched, sent)
		assert.Nil(t, sent.Filters)
		assert.Equal(t, "sent-checksum", sent.Checksum)
	})
}
