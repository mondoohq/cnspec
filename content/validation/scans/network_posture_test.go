// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package scans

import (
	"context"
	"fmt"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/exec"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers"
)

type networkPolicyCoverageFixture struct {
	id                      string
	interfaces              []string
	adminNetworkPolicies    []string
	adminDefaultDenyIngress bool
	adminDefaultDenyEgress  bool
}

// networkPostureTestRuntime serves k8s.networkPolicyCoverages from fixtures
// under the schemas loaded by networkPostureRuntime.
type networkPostureTestRuntime struct {
	*providers.Runtime
	coverages []networkPolicyCoverageFixture
}

func (r *networkPostureTestRuntime) WithContext(_ context.Context) llx.Runtime {
	return r
}

func (r *networkPostureTestRuntime) CreateResource(name string, _ map[string]*llx.Primitive) (llx.Resource, error) {
	return &llx.MockResource{Name: name, ID: name}, nil
}

func (r *networkPostureTestRuntime) WatchAndUpdate(resource llx.Resource, field string, _ string, callback func(res any, err error)) error {
	switch resource.MqlName() {
	case "k8s":
		if field == "networkPolicyCoverages" {
			ids := make([]string, len(r.coverages))
			byID := make(map[string]networkPolicyCoverageFixture, len(r.coverages))
			for i, coverage := range r.coverages {
				ids[i] = coverage.id
				byID[coverage.id] = coverage
			}
			sort.Strings(ids)
			list := make([]any, 0, len(ids))
			for _, id := range ids {
				list = append(list, &llx.MockResource{Name: "k8s.networkPolicyCoverage", ID: id})
			}
			callback(list, nil)
			return nil
		}
	case "k8s.networkPolicyCoverage":
		for _, coverage := range r.coverages {
			if coverage.id != resource.MqlID() {
				continue
			}
			var value any
			switch field {
			case "interfaces":
				value = stringSliceToAny(coverage.interfaces)
			case "adminNetworkPolicies":
				value = stringSliceToAny(coverage.adminNetworkPolicies)
			case "adminDefaultDenyIngress":
				value = coverage.adminDefaultDenyIngress
			case "adminDefaultDenyEgress":
				value = coverage.adminDefaultDenyEgress
			default:
				callback(nil, fmt.Errorf("unexpected field %q on %s", field, resource.MqlName()))
				return nil
			}
			callback(value, nil)
			return nil
		}
	}
	return fmt.Errorf("unexpected resource %q field %q", resource.MqlName(), field)
}

func stringSliceToAny(values []string) []any {
	out := make([]any, len(values))
	for i := range values {
		out[i] = values[i]
	}
	return out
}

func TestNetworkPostureAdminPolicyDenySemantics(t *testing.T) {
	bundle, err := policy.DefaultBundleLoader().BundleFromPaths("../../mondoo-kubernetes-network-posture.mql.yaml")
	require.NoError(t, err)
	require.Len(t, bundle.Queries, 6)

	const queryUID = "mondoo-kubernetes-network-posture-admin-policy-deny-semantics"
	var queryMQL string
	for _, query := range bundle.Queries {
		if query.Uid == queryUID {
			queryMQL = query.Mql
			break
		}
	}
	require.NotEmpty(t, queryMQL)

	tests := []struct {
		name      string
		coverages []networkPolicyCoverageFixture
		want      bool
	}{
		{
			name:      "no coverage records passes",
			coverages: nil,
			want:      true,
		},
		{
			name: "coverage without admin policy references passes",
			coverages: []networkPolicyCoverageFixture{{
				id:         "native-only",
				interfaces: []string{"primary"},
			}},
			want: true,
		},
		{
			name: "admin policy with catch-all deny passes",
			coverages: []networkPolicyCoverageFixture{{
				id:                      "admin-deny-ingress",
				adminNetworkPolicies:    []string{"default-deny"},
				adminDefaultDenyIngress: true,
			}},
			want: true,
		},
		{
			name: "admin policy without catch-all deny fails",
			coverages: []networkPolicyCoverageFixture{{
				id:                   "admin-scoped-deny",
				adminNetworkPolicies: []string{"allow-only-one-peer"},
			}},
			want: false,
		},
		{
			name: "mixed records fail when any admin policy lacks catch-all deny",
			coverages: []networkPolicyCoverageFixture{{
				id:                     "admin-deny-egress",
				adminNetworkPolicies:   []string{"default-deny-egress"},
				adminDefaultDenyEgress: true,
				interfaces:             []string{"primary"},
			}, {
				id:                   "admin-scoped",
				adminNetworkPolicies: []string{"scoped"},
			}},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runtime := &networkPostureTestRuntime{
				Runtime:   networkPostureRuntime(t),
				coverages: tt.coverages,
			}
			code, err := mqlc.Compile(queryMQL, nil, mqlc.NewConfig(runtime.Schema(), mql.DefaultFeatures))
			require.NoError(t, err)

			results, err := exec.ExecuteCode(runtime, code, nil, mql.DefaultFeatures)
			require.NoError(t, err)
			require.NotEmpty(t, results)

			var got *llx.RawResult
			for _, result := range llx.ReturnValuesV2(code, func(checksum string) (*llx.RawResult, bool) {
				res, ok := results[checksum]
				return res, ok
			}) {
				got = result
			}
			require.NotNil(t, got)
			require.NoError(t, got.Data.Error)
			assert.Equal(t, tt.want, got.Data.Value)
		})
	}
}
