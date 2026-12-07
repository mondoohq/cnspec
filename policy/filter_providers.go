// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"maps"
	"path"
	"slices"

	"go.mondoo.com/mql"
	"go.mondoo.com/mql/llx"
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

// AssetFilterProviders returns, for each filter that compiles with the
// schema, the names of the providers whose resources the filter reads. The
// schema must have the resources of every provider.
//
// A filter that reads only built-in resources has an entry with no
// providers. A filter that does not compile has no entry: its providers are
// not known.
func AssetFilterProviders(filters []*Mquery, schema resources.ResourcesSchema) []*FilterProviders {
	conf := mqlc.NewConfig(schema, mql.DefaultFeatures)
	res := []*FilterProviders{}
	for _, filter := range filters {
		bundle, err := mqlc.Compile(filter.Mql, nil, conf)
		if err != nil {
			continue
		}
		res = append(res, &FilterProviders{CodeId: filter.CodeId, Providers: providersOfCode(bundle.CodeV2, schema)})
	}
	return res
}

// ProvidersByFilter returns the providers of each filter by code ID, for the
// filters whose providers the service knows. A filter without an entry is
// not known. Without providers_known no filter is known.
func (r *GetPolicyFiltersV2Resp) ProvidersByFilter() map[string][]string {
	res := map[string][]string{}
	if !r.GetProvidersKnown() {
		return res
	}
	for _, p := range r.GetProviders() {
		res[p.CodeId] = p.Providers
	}
	return res
}

// providersOfCode returns the names of the providers that the code reads,
// sorted. The code reads a provider when it creates one of its resources, or
// when it reads a field that the provider has for a resource.
func providersOfCode(code *llx.CodeV2, schema resources.ResourcesSchema) []string {
	names := map[string]struct{}{}
	for _, block := range code.Blocks {
		for _, chunk := range block.Chunks {
			addProviderNames(names, providerIDsOfChunk(chunk, code, schema))
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// addProviderNames adds the names of the providers with the given IDs. The
// name is the last part of the ID ("go.mondoo.com/mql/providers/aws"). It
// leaves out the built-in resources.
func addProviderNames(names map[string]struct{}, providerIDs []string) {
	for _, id := range providerIDs {
		if id == "" {
			continue
		}
		if name := path.Base(id); name != coreProvider {
			names[name] = struct{}{}
		}
	}
}

// providerIDsOfChunk returns the IDs of the providers that one call of the
// code reads. Only a function call reads a provider.
func providerIDsOfChunk(chunk *llx.Chunk, code *llx.CodeV2, schema resources.ResourcesSchema) []string {
	if chunk.Call != llx.Chunk_FUNCTION {
		return nil
	}
	if createsResource(chunk) {
		return providerIDsOfResource(schema.Lookup(chunk.Id))
	}
	return providerIDsOfField(boundResource(chunk, code), chunk.Id, schema)
}

// createsResource reports if the call is not bound to another value: it is
// the name of a resource.
func createsResource(chunk *llx.Chunk) bool {
	return chunk.Function == nil || chunk.Function.Binding == 0
}

// boundResource returns the name of the resource that the call is bound to,
// or "" when it is bound to a value that is not a resource.
func boundResource(chunk *llx.Chunk, code *llx.CodeV2) string {
	typ := code.Chunk(chunk.Function.Binding).DereferencedTypeV2(code)
	if !typ.IsResource() {
		return ""
	}
	return typ.ResourceName()
}

// providerIDsOfResource returns the provider of a resource, and the other
// providers that have a resource with the same name. Which of them a client
// uses depends on its connection, so the filter needs all of them.
func providerIDsOfResource(info *resources.ResourceInfo) []string {
	if info == nil {
		return nil
	}
	ids := []string{info.Provider}
	for _, other := range info.Others {
		ids = append(ids, other.Provider)
	}
	return ids
}

// providerIDsOfField returns the provider of a field of a resource. A
// provider can add fields to a resource of another provider: the os provider
// has asset.purl, and the asset resource is built in. A call on a resource
// that is not a field (a built-in function) has no provider.
func providerIDsOfField(resource string, field string, schema resources.ResourcesSchema) []string {
	if resource == "" {
		return nil
	}
	_, info := schema.LookupField(resource, field)
	if info == nil {
		return nil
	}
	ids := []string{info.Provider}
	for _, other := range info.Others {
		ids = append(ids, other.Provider)
	}
	return ids
}
