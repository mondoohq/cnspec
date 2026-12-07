// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package executor

import (
	"path"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
)

// A service that has the schema of every provider compiled the filters and
// named the providers each one reads (GetPolicyFiltersV2Resp.providers). A
// filter that compiled there and does not compile on the client, with the
// schemas of its providers installed, is a difference between the two that
// someone must look at: the filter counts as not matched, so its checks do
// not run. ExecuteFilterQueries logs a filter that does not compile at debug
// level, because without this knowledge it is the normal case.

// warnOfKnownFiltersThatDoNotCompile logs a warning for each filter that the
// service could compile and the client cannot, with its providers.
func (r filterRun) warnOfKnownFiltersThatDoNotCompile(filters []*policy.Mquery) {
	for _, m := range knownFiltersThatDoNotCompile(filters, r.providers, r.runtime.Schema()) {
		log.Warn().Str("mql", m.Mql).Strs("providers", r.providers[m.CodeId].GetProviders()).
			Msg("asset filter does not compile with the schemas of its providers, it counts as not matched")
	}
}

// knownFiltersThatDoNotCompile returns the filters with known providers that
// do not compile with the schema, when the schema has those providers. A
// filter whose provider is not installed is left out: the scan already said
// that the provider is missing.
func knownFiltersThatDoNotCompile(filters []*policy.Mquery, providers map[string]*policy.QueryProviders, schema resources.ResourcesSchema) []*policy.Mquery {
	conf := mqlc.NewConfig(schema, mql.DefaultFeatures)
	var res []*policy.Mquery
	for _, m := range filters {
		entry, known := providers[m.CodeId]
		if !known {
			continue
		}
		if _, err := mqlc.Compile(m.Mql, nil, conf); err == nil {
			continue
		}
		if hasProviders(schema, entry.GetProviders()) {
			res = append(res, m)
		}
	}
	return res
}

// hasProviders reports if the schema has resources of each named provider.
func hasProviders(schema resources.ResourcesSchema, names []string) bool {
	if len(names) == 0 {
		return true
	}
	installed := providerNames(schema)
	for _, name := range names {
		if _, ok := installed[name]; !ok {
			return false
		}
	}
	return true
}

// providerNames returns the names of the providers that have a resource in
// the schema. The name is the last part of the provider ID.
func providerNames(schema resources.ResourcesSchema) map[string]struct{} {
	res := map[string]struct{}{}
	for _, info := range schema.AllResources() {
		res[path.Base(info.Provider)] = struct{}{}
	}
	return res
}
