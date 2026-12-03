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

func dependentFilter(codeID string, mql string, dependsOn ...string) *policy.Mquery {
	f := &policy.Mquery{CodeId: codeID, Mql: mql}
	if len(dependsOn) != 0 {
		f.Filters = &policy.Filters{Items: map[string]*policy.Mquery{}}
		for _, d := range dependsOn {
			f.Filters.Items[d] = &policy.Mquery{CodeId: d}
		}
	}
	return f
}

func matchedCodeIDs(t *testing.T, filters ...*policy.Mquery) []string {
	t.Helper()
	matched, errs := ExecuteFilterQueries(context.Background(), testutils.LinuxMock(), filters, 5*time.Second)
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
			dependentFilter("group-matches", "1 == 1"),
			dependentFilter("group-does-not-match", "1 == 2"),
			dependentFilter("query-in-matching-group", "2 == 2", "group-matches"),
			// This filter is true, but its group does not match, so it does not run.
			dependentFilter("query-in-other-group", "3 == 3", "group-does-not-match"),
		))
	})

	t.Run("a dependent filter still has to match itself", func(t *testing.T) {
		assert.Equal(t, []string{"group-matches"}, matchedCodeIDs(t,
			dependentFilter("group-matches", "1 == 1"),
			dependentFilter("query-in-matching-group", "2 == 3", "group-matches"),
		))
	})

	t.Run("one matching filter of several is enough", func(t *testing.T) {
		assert.Equal(t, []string{"group-matches", "query-in-both-groups"}, matchedCodeIDs(t,
			dependentFilter("group-matches", "1 == 1"),
			dependentFilter("group-does-not-match", "1 == 2"),
			dependentFilter("query-in-both-groups", "2 == 2", "group-does-not-match", "group-matches"),
		))
	})

	t.Run("filters without dependencies all run", func(t *testing.T) {
		assert.Equal(t, []string{"a", "c"}, matchedCodeIDs(t,
			dependentFilter("a", "1 == 1"),
			dependentFilter("b", "1 == 2"),
			dependentFilter("c", "2 == 2"),
		))
	})
}
