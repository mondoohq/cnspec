// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
)

// Each execution query of a resolved policy names the providers that its code
// reads. The resolved policy is for one asset: it has the variant that
// matched, and not the one that did not.
//
// The schema of the test has the built-in resources and the resources of the
// os and the network provider.
func TestResolve_ExecutionQueriesNameTheirProviders(t *testing.T) {
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy-one
  groups:
  - filters: "true"
    checks:
    - uid: check-with-variants
    - uid: asset-has-purl
    - uid: users-below-the-limit
queries:
- uid: check-with-variants
  variants:
  - uid: variant-that-matches
  - uid: variant-that-does-not-match
- uid: variant-that-matches
  filters: "true"
  mql: service("sshd").installed
- uid: variant-that-does-not-match
  filters: asset.platform == "does-not-match"
  mql: tls("mondoo.com").certificates != empty
- uid: asset-has-purl
  mql: asset.purl != empty
- uid: users-below-the-limit
  mql: users.length < props.limit
  props:
  - uid: limit
    mql: return dns("mondoo.com").mx.length
`)
	variantThatMatches, variantThatDoesNotMatch := b.Queries[1], b.Queries[2]
	assetHasPurl, usersBelowTheLimit := b.Queries[3], b.Queries[4]
	limit := usersBelowTheLimit.Props[0]

	srv := initResolver(t, []*testAsset{{asset: "asset1", policies: []string{policyMrn("policy-one")}}}, []*policy.Bundle{b})
	rp, err := srv.Resolve(context.Background(), &policy.ResolveReq{
		PolicyMrn:    "asset1",
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)
	queries := rp.ExecutionJob.Queries

	require.Len(t, queries, 4)
	assert.Equal(t, []string{"os"}, queries[variantThatMatches.CodeId].Providers)
	// The os provider adds the field purl to the asset resource of the core
	// provider.
	assert.Equal(t, []string{"core", "os"}, queries[assetHasPurl.CodeId].Providers)
	assert.Equal(t, []string{"os"}, queries[usersBelowTheLimit.CodeId].Providers)
	// A property is an execution query of its own.
	assert.Equal(t, []string{"network"}, queries[limit.CodeId].Providers)
	// The asset does not run the other variant, so the network provider of
	// that variant is in no execution query.
	assert.NotContains(t, queries, variantThatDoesNotMatch.CodeId)
}
