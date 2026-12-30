// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

// The schema of the Linux mock has the built-in resources and the resources
// of the os and the network provider.
func TestProvidersOfCompiledMql(t *testing.T) {
	conf := mqlc.NewConfig(testutils.LinuxMock().Schema(), mql.DefaultFeatures)

	tests := []struct {
		name string
		mql  string
		want []string
	}{
		{"the provider of the asset resource", `asset.platform == "debian"`, []string{"core"}},
		{"a resource of a provider", `service("sshd").installed`, []string{"os"}},
		{"two providers in one expression", `asset.family.contains("unix") && service("sshd").installed`, []string{"core", "os"}},
		{"two providers, sorted", `service("sshd").installed && dns("mondoo.com").mx != empty`, []string{"network", "os"}},
		{"a resource inside a block", `users.where(name == "root") != empty`, []string{"os"}},
		// The asset resource is built in. The os provider adds the field purl.
		{"a field that a provider adds to a resource of another provider", `asset.purl != empty`, []string{"core", "os"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bundle, err := mqlc.Compile(tt.mql, nil, conf)
			require.NoError(t, err)

			assert.Equal(t, tt.want, providersOfCompiledMql(bundle.ProviderSchemas, bundle.MinProviderVersions))
		})
	}

	t.Run("the providers of both records", func(t *testing.T) {
		assert.Equal(t, []string{"aws", "core", "os"}, providersOfCompiledMql(
			map[string]string{"core": "13.0.0", "aws": "13.2.0"},
			map[string]string{"core": "9.0.0", "os": "11.3.1"},
		))
	})
}

// compiledWithLinuxMock compiles the bundle once, with the schema of the
// Linux mock, as a scan does.
func compiledWithLinuxMock(t *testing.T, bundleYaml string) *Bundle {
	t.Helper()
	bundle, err := BundleFromYAML([]byte(bundleYaml))
	require.NoError(t, err)
	bundle.Prepare()
	_, err = bundle.Compile(context.Background(), testutils.LinuxMock().Schema(), nil)
	require.NoError(t, err)
	return bundle
}

// codeIDOf returns the code ID of MQL that needs no properties: the key of a
// filter in its set.
func codeIDOf(t *testing.T, mqlSnippet string) string {
	t.Helper()
	code, err := mqlc.Compile(mqlSnippet, nil, mqlc.NewConfig(testutils.LinuxMock().Schema(), mql.DefaultFeatures))
	require.NoError(t, err)
	return code.CodeV2.Id
}

// The compile of a bundle sets, on each query, filter and property, the
// providers that its MQL reads.
func TestBundleCompile_SetsTheProvidersOfEachMql(t *testing.T) {
	bundle := compiledWithLinuxMock(t, `
policies:
  - uid: policy-one
    require:
      - provider: os
    props:
      - uid: limit
        mql: return users.length
    groups:
      - filters: asset.family.contains("unix")
        checks:
          - uid: check-with-a-filter
            filters: dns("mondoo.com").mx != empty
            mql: service("sshd").installed
          - uid: check-with-variants
          - uid: shared-check
    risk_factors:
      - uid: risk-one
        magnitude: 0.5
        filters: asset.platform == "debian"
        checks:
          - uid: risk-check
            mql: ports.listening != empty
queries:
  - uid: check-with-variants
    title: A check with one variant
    variants:
      - uid: the-variant
  - uid: the-variant
    filters: asset.kind == "baremetal"
    mql: packages.length > 0
  - uid: shared-check
    mql: users.length > 0
`)
	policy := bundle.Policies[0]
	group := policy.Groups[0]
	checkWithAFilter, entryWithVariants, entryOfSharedCheck := group.Checks[0], group.Checks[1], group.Checks[2]
	checkWithVariants, theVariant, sharedCheck := bundle.Queries[0], bundle.Queries[1], bundle.Queries[2]
	risk := policy.RiskFactors[0]

	assert.Equal(t, []string{"os"}, checkWithAFilter.Providers, "a check")
	assert.Equal(t, []string{"os"}, theVariant.Providers, "a variant")
	assert.Equal(t, []string{"os"}, policy.Props[0].Providers, "a property")
	assert.Equal(t, []string{"os"}, risk.Checks[0].Providers, "a check of a risk factor")
	assert.Equal(t, []string{"core"}, group.Filters.Items[codeIDOf(t, `asset.family.contains("unix")`)].Providers, "the filter of a group")
	assert.Equal(t, []string{"network"}, checkWithAFilter.Filters.Items[codeIDOf(t, `dns("mondoo.com").mx != empty`)].Providers, "the filter of a check")
	assert.Equal(t, []string{"core"}, theVariant.Filters.Items[codeIDOf(t, `asset.kind == "baremetal"`)].Providers, "the filter of a variant")
	assert.Equal(t, []string{"core"}, risk.Filters.Items[codeIDOf(t, `asset.platform == "debian"`)].Providers, "the filter of a risk factor")

	// A query that a group refers to is compiled on a copy. Its providers
	// are written back to the query of the bundle and to the entry of the
	// group, as its code ID is.
	assert.Equal(t, []string{"os"}, sharedCheck.Providers, "a query of the bundle that a group refers to")
	assert.Equal(t, []string{"os"}, entryOfSharedCheck.Providers, "the entry of a group that refers to a query")

	// A query with variants has no MQL of its own.
	assert.Empty(t, checkWithVariants.Providers)
	assert.Empty(t, entryWithVariants.Providers)
}

// A filter that is compiled on its own keeps its providers too.
func TestRefreshAsFilter_SetsTheProviders(t *testing.T) {
	conf := mqlc.NewConfig(testutils.LinuxMock().Schema(), mql.DefaultFeatures)
	filter := &Mquery{Mql: `asset.family.contains("unix") && service("sshd").installed`}

	_, err := filter.RefreshAsFilter("//test.sth/policies/policy-one", conf)
	require.NoError(t, err)

	assert.Equal(t, []string{"core", "os"}, filter.Providers)
}

// The providers of a query are derived from its MQL, which is in the
// checksum with its code ID. The providers themselves are not, so content
// that was compiled before a query kept its providers keeps its checksums.
func TestMquery_ProvidersAreNotInTheChecksum(t *testing.T) {
	conf := mqlc.NewConfig(testutils.LinuxMock().Schema(), mql.DefaultFeatures)
	query := &Mquery{Mrn: "//test.sth/queries/sshd-is-installed", Mql: `service("sshd").installed`}
	_, err := query.RefreshChecksumAndType(nil, nil, conf)
	require.NoError(t, err)
	require.Equal(t, []string{"os"}, query.Providers)
	checksumWithProviders := query.Checksum

	query.Providers = nil
	require.NoError(t, query.RefreshChecksum(context.Background(), conf, nil))

	assert.Equal(t, checksumWithProviders, query.Checksum)
}

func TestMquery_RefreshProviders(t *testing.T) {
	conf := mqlc.NewConfig(testutils.LinuxMock().Schema(), mql.DefaultFeatures)

	t.Run("it sets the providers and leaves the MRN, the code ID and the checksum", func(t *testing.T) {
		filter := &Mquery{
			Mrn:      "//test.sth/filter/has-sshd",
			CodeId:   "code-id-of-the-filter",
			Checksum: "checksum-of-the-filter",
			Mql:      `asset.family.contains("unix") && service("sshd").installed`,
		}

		require.NoError(t, filter.RefreshProviders(conf))

		assert.Equal(t, []string{"core", "os"}, filter.Providers)
		assert.Equal(t, "//test.sth/filter/has-sshd", filter.Mrn)
		assert.Equal(t, "code-id-of-the-filter", filter.CodeId)
		assert.Equal(t, "checksum-of-the-filter", filter.Checksum)
	})

	t.Run("a query that does not compile keeps its providers", func(t *testing.T) {
		filter := &Mquery{Mql: `thisresourcedoesnotexist.field == 1`, Providers: []string{"os"}}

		require.Error(t, filter.RefreshProviders(conf))

		assert.Equal(t, []string{"os"}, filter.Providers)
	})
}
