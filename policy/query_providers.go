// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"maps"
	"slices"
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
	names := map[string]struct{}{}
	for name := range providerSchemas {
		names[name] = struct{}{}
	}
	for name := range minProviderVersions {
		names[name] = struct{}{}
	}
	return slices.Sorted(maps.Keys(names))
}
