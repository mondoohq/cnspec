// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
)

// A client sends back the asset filters it received, unchanged. A filter that
// carries dependencies (see Bundle.AssetFiltersWithDependencies) holds entries
// that are only code IDs, with no MQL. The resolver must not try to compile
// them: every client does this, also one that does not know about dependencies.
func TestResolve_AssetFiltersWithDependencies(t *testing.T) {
	ctx := context.Background()
	srv := overlayServices(t)

	_, err := srv.SetBundle(ctx, parseBundle(t, overlayBasePolicy))
	require.NoError(t, err)

	_, err = srv.Assign(ctx, &policy.PolicyAssignment{
		AssetMrn:   "asset1",
		PolicyMrns: []string{"//policy.api.mondoo.app/policies/mondoo-aws-security"},
	})
	require.NoError(t, err)

	withoutDependencies, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn:    "asset1",
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)
	require.NotEmpty(t, withoutDependencies.ExecutionJob.Queries)

	withDependencies, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn: "asset1",
		AssetFilters: []*policy.Mquery{{
			Mql: "true",
			Filters: &policy.Filters{Items: map[string]*policy.Mquery{
				"group-filter": {CodeId: "group-filter"},
			}},
		}},
	})
	require.NoError(t, err)

	require.Equal(t, withoutDependencies.GraphExecutionChecksum, withDependencies.GraphExecutionChecksum)
	require.Equal(t, withoutDependencies.FiltersChecksum, withDependencies.FiltersChecksum)
	require.Equal(t, len(withoutDependencies.ExecutionJob.Queries), len(withDependencies.ExecutionJob.Queries))
}
