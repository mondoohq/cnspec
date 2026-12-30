// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"maps"
	"slices"

	"go.mondoo.com/mql/mqlc"
)

// A compiled query, filter or property keeps the names of the providers that
// its MQL reads (the field `providers`). The compile sets them next to the
// code ID, so code that has a compiled bundle can tell which providers its
// MQL needs without a second compile.

// providersOfCompiledMql returns the names of the providers that compiled MQL
// reads, sorted. It leaves no provider out: the provider of the resources
// that a client has built in today ("core") is in the result too.
//
// mql records them when it compiles: the code bundle names each provider
// whose resources or fields the code touches, in provider_schemas (with the
// version the compiler saw) and in min_provider_versions (with the oldest
// version that has them). A field that a provider adds to a resource of
// another provider counts for the provider that adds it.
func providersOfCompiledMql(providerSchemas map[string]string, minProviderVersions map[string]string) []string {
	names := map[string]string{}
	maps.Copy(names, providerSchemas)
	maps.Copy(names, minProviderVersions)
	return slices.Sorted(maps.Keys(names))
}

// RefreshProviders compiles the MQL of the query and sets the providers that
// it reads. It is for a query that was compiled before and has lost its
// providers, for example a filter that a service reads back from a store
// that does not keep them.
//
// The MRN, the code ID and the checksum of the query do not change. A query
// that does not compile keeps the providers it has, and the error says why.
// It compiles without properties, which is what an asset filter needs.
func (m *Mquery) RefreshProviders(conf mqlc.CompilerConfig) error {
	bundle, err := m.Compile(nil, conf)
	if err != nil {
		return err
	}
	m.Providers = providersOfCompiledMql(bundle.ProviderSchemas, bundle.MinProviderVersions)
	return nil
}
