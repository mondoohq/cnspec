// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"errors"

	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/exec"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
	"google.golang.org/protobuf/proto"
)

// The platform catalog of a provider is the list of platforms that it can set
// on an asset: the name, family, kind and runtime of each. A released
// provider has it in its config file. This file has what the lint needs to
// run MQL on it: the catalog of the installed providers, a schema that has
// only the asset with these four fields, one pretend asset for each catalog
// entry, and a runtime that answers from such an asset.

// catalogFields are the fields of the asset resource that a catalog entry
// declares.
var catalogFields = []string{"platform", "family", "kind", "runtime"}

// catalogSchema returns a schema that has only the asset resource, with only
// the fields of a catalog entry. It returns nil when the schema has no asset
// resource.
func catalogSchema(schema resources.ResourcesSchema) *resources.Schema {
	asset := schema.Lookup("asset")
	if asset == nil {
		return nil
	}

	catalogAsset := proto.Clone(asset).(*resources.ResourceInfo)
	catalogAsset.Fields = map[string]*resources.Field{}
	for _, name := range catalogFields {
		if field, ok := asset.Fields[name]; ok {
			catalogAsset.Fields[name] = field
		}
	}
	return &resources.Schema{Resources: map[string]*resources.ResourceInfo{"asset": catalogAsset}}
}

// requiredProviderPlatforms returns the platform catalogs of the providers
// that the policies and query packs of the bundle require. It reads them from
// the installed providers. It returns nothing when the bundle requires no
// provider, or when one of them is not installed or declares no platforms:
// the rule cannot judge a filter without the full catalog.
func requiredProviderPlatforms(b *policy.Bundle) []*plugin.PlatformInfo {
	installed, err := providers.ListActive()
	if err != nil {
		return nil
	}

	var requires []*policy.Requirement
	for _, p := range b.Policies {
		requires = append(requires, p.Require...)
	}
	for _, pack := range b.Packs {
		requires = append(requires, pack.Require...)
	}

	var catalog []*plugin.PlatformInfo
	for _, require := range requires {
		if require.Provider == "" {
			continue
		}
		provider := installed.Lookup(providers.ProviderLookup{ID: require.Id, ProviderName: require.Provider})
		if provider == nil || len(provider.Platforms) == 0 {
			return nil
		}
		catalog = append(catalog, provider.Platforms...)
	}
	return catalog
}

// catalogAsset has the fields of the asset resource that a catalog entry
// declares, by field name.
type catalogAsset map[string]any

// catalogAssets returns one asset for each combination of kind and runtime
// of each catalog entry. An entry that declares no kind or no runtime gives
// assets without that field.
func catalogAssets(catalog []*plugin.PlatformInfo) []catalogAsset {
	var assets []catalogAsset
	for _, entry := range catalog {
		family := make([]any, len(entry.Family))
		for i, f := range entry.Family {
			family[i] = f
		}
		for _, kind := range valuesOrOneEmpty(entry.Kind) {
			for _, runtime := range valuesOrOneEmpty(entry.Runtime) {
				asset := catalogAsset{"platform": entry.Name, "family": family}
				if kind != "" {
					asset["kind"] = kind
				}
				if runtime != "" {
					asset["runtime"] = runtime
				}
				assets = append(assets, asset)
			}
		}
	}
	return assets
}

func valuesOrOneEmpty(values []string) []string {
	if len(values) == 0 {
		return []string{""}
	}
	return values
}

const (
	filterIsTrue = iota
	filterIsFalse
	// filterHasNoResult is for a filter that reads something the catalog
	// asset does not have.
	filterHasNoResult
)

// filterResult runs the compiled filter on one catalog asset. A filter is
// true when each of its statements is true. One statement that is false makes
// the filter false, also when another statement has no result.
func filterResult(code *llx.CodeBundle, conf mqlc.CompilerConfig, asset catalogAsset) int {
	runtime := &catalogRuntime{schema: conf.Schema, asset: asset}
	results, err := exec.ExecuteCode(runtime, code, nil, conf.Features)
	if err != nil {
		return filterHasNoResult
	}

	result := filterIsTrue
	for _, value := range llx.ReturnValuesV2(code, catalogResults(results).get) {
		if value == nil || value.Data == nil || value.Data.Error != nil {
			result = filterHasNoResult
			continue
		}
		if truthy, _ := value.Data.IsTruthy(); !truthy {
			return filterIsFalse
		}
	}
	return result
}

type catalogResults map[string]*llx.RawResult

func (r catalogResults) get(checksum string) (*llx.RawResult, bool) {
	res, ok := r[checksum]
	return res, ok
}

var errNotInCatalog = errors.New("the platform catalog does not have this value")

// catalogRuntime is the runtime of one catalog asset. It has the asset
// resource with the fields of the catalog entry, and no other resource.
type catalogRuntime struct {
	schema resources.ResourcesSchema
	asset  catalogAsset
}

func (r *catalogRuntime) CreateResource(name string, _ map[string]*llx.Primitive) (llx.Resource, error) {
	if name != "asset" {
		return nil, errNotInCatalog
	}
	return &llx.MockResource{Name: "asset"}, nil
}

func (r *catalogRuntime) WatchAndUpdate(resource llx.Resource, field string, _ string, callback func(res any, err error)) error {
	value, ok := r.asset[field]
	if resource.MqlName() != "asset" || !ok {
		callback(nil, errNotInCatalog)
		return nil
	}
	callback(value, nil)
	return nil
}

func (r *catalogRuntime) CloneResource(llx.Resource, string, []string, map[string]*llx.Primitive) (llx.Resource, error) {
	return nil, errNotInCatalog
}

func (r *catalogRuntime) Schema() resources.ResourcesSchema { return r.schema }
func (r *catalogRuntime) AssetMRN() string                  { return "" }
func (r *catalogRuntime) Unregister(string) error           { return nil }
func (r *catalogRuntime) Close()                            {}
func (r *catalogRuntime) Recording() llx.Recording          { return nil }
func (r *catalogRuntime) SetRecording(llx.Recording) error  { return nil }
func (r *catalogRuntime) AssetUpdated(*inventory.Asset)     {}
