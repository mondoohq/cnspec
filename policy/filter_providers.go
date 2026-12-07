// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"maps"
	"slices"

	"go.mondoo.com/mql"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
)

// A client compiles an asset filter with the resource schemas of the
// providers it has. A filter that reads a resource of another provider does
// not compile there, and the client cannot tell which provider it lacks. A
// service that has the schema of every provider can say. GetPolicyFiltersV2
// reports these providers next to the filters, so a client installs a schema
// only for the filters it runs (see executor.ExecuteFilterQueriesByLevel).

// coreProvider has the resources that every client has built in.
const coreProvider = "core"

// AssetFilterProviders returns, by the code ID of each filter that compiles
// with the schema, the names of the providers whose resources the filter
// reads. The schema must have the resources of every provider. The result is
// the providers field of a GetPolicyFiltersV2 response.
//
// A filter that reads only built-in resources has an entry with no
// providers. A filter that does not compile has no entry: its providers are
// not known.
func AssetFilterProviders(filters []*Mquery, schema resources.ResourcesSchema) map[string]*QueryProviders {
	conf := mqlc.NewConfig(schema, mql.DefaultFeatures)
	res := map[string]*QueryProviders{}
	for _, filter := range filters {
		bundle, err := mqlc.Compile(filter.Mql, nil, conf)
		if err != nil {
			continue
		}
		res[filter.CodeId] = &QueryProviders{Providers: providersOfCompiledMql(bundle.ProviderSchemas, bundle.MinProviderVersions)}
	}
	return res
}

// providersOfCompiledMql returns the names of the providers that compiled MQL
// reads, sorted, without the built-in resources.
//
// mql records them when it compiles: the code bundle names each provider
// whose resources or fields the code touches, in provider_schemas (with the
// version the compiler saw) and in min_provider_versions (with the oldest
// version that has them). A field that a provider adds to a resource of
// another provider counts for the provider that adds it: the os provider has
// asset.purl, and the asset resource is built in.
func providersOfCompiledMql(providerSchemas map[string]string, minProviderVersions map[string]string) []string {
	names := map[string]struct{}{}
	for name := range providerSchemas {
		names[name] = struct{}{}
	}
	for name := range minProviderVersions {
		names[name] = struct{}{}
	}
	delete(names, coreProvider)
	return slices.Sorted(maps.Keys(names))
}
