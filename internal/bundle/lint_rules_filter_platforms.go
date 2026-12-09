// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/exec"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
)

// FilterMatchesNoPlatformRuleID is for a filter that selects none of the
// platforms that the providers of the bundle can set on an asset.
const FilterMatchesNoPlatformRuleID = "filter-matches-no-platform"

// lintFilterPlatforms runs each filter of the bundle on one asset for each
// platform in the catalog, and reports a filter that selects none of them.
//
// Such a filter never selects an asset, so its checks never run. A family
// that is used as a platform is a frequent cause: the tailscale provider sets
// "tailscale-org", "tailscale-device" and "tailscale-user", and "tailscale"
// is only their family, so `asset.platform == "tailscale"` selects no asset.
//
// The catalog is the list of platforms that a provider declares: the name,
// family, kind and runtime that it can set on an asset. The asset of a run
// has only these four fields. A filter that reads something else, such as
// asset.version or a resource of a provider, has no result on that asset, and
// the rule does not report it.
func lintFilterPlatforms(conf mqlc.CompilerConfig, filename string, b *Bundle, catalog []*plugin.PlatformInfo) []*Entry {
	if len(catalog) == 0 {
		return nil
	}

	lint := &filterPlatformLint{
		conf:     conf,
		filename: filename,
		assets:   catalogAssets(catalog),
		selects:  map[string]bool{},
	}
	lint.addBundle(b)
	return lint.entries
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

// filterPlatformLint collects the findings of the rule in one bundle.
type filterPlatformLint struct {
	conf     mqlc.CompilerConfig
	filename string
	assets   []catalogAsset
	// selects has the result of selectsAnAsset for each filter that was run.
	// A bundle repeats the same filter on many checks.
	selects map[string]bool
	entries []*Entry
}

func (l *filterPlatformLint) addBundle(b *Bundle) {
	for _, q := range b.Queries {
		l.addQuery(q)
	}
	for _, p := range b.Policies {
		policy := fmt.Sprintf("policy '%s'", policyDisplayID(p))
		for i, group := range p.Groups {
			l.addFilters(fmt.Sprintf("%s %s", policy, groupDisplay(group.Uid, group.Title, i)), group.Filters)
			l.addQueries(group.Checks)
			l.addQueries(group.Queries)
		}
	}
	for _, pack := range b.Packs {
		queryPack := fmt.Sprintf("query pack '%s'", queryPackDisplayID(pack))
		l.addFilters(queryPack, pack.Filters)
		l.addQueries(pack.Queries)
		for i, group := range pack.Groups {
			l.addFilters(fmt.Sprintf("%s %s", queryPack, groupDisplay(group.Uid, group.Title, i)), group.Filters)
			l.addQueries(group.Queries)
		}
	}
}

func (l *filterPlatformLint) addQueries(queries []*Mquery) {
	for _, q := range queries {
		l.addQuery(q)
	}
}

func (l *filterPlatformLint) addQuery(q *Mquery) {
	if q == nil {
		return
	}
	l.addFilters(fmt.Sprintf("query '%s'", queryDisplayID(q)), q.Filters)
}

// addFilters adds one finding for each filter of the block that selects no
// asset. It reads the items in the order of their keys, so that the findings
// have a stable order.
func (l *filterPlatformLint) addFilters(subject string, filters *Filters) {
	if filters == nil {
		return
	}

	for _, key := range slices.Sorted(maps.Keys(filters.Items)) {
		filter := filters.Items[key]
		if filter == nil || filter.Mql == "" || l.selectsAnAsset(filter.Mql) {
			continue
		}
		l.entries = append(l.entries, &Entry{
			RuleID:   FilterMatchesNoPlatformRuleID,
			Level:    LevelError,
			Message:  fmt.Sprintf("%s has a filter that selects none of the platforms that the required providers can set on an asset, so it never applies: %s", subject, strings.Join(strings.Fields(filter.Mql), " ")),
			Location: []Location{{File: l.filename, Line: filters.FileContext.Line, Column: filters.FileContext.Column}},
		})
	}
}

// selectsAnAsset reports if the filter is true for one of the catalog assets.
// It also reports true when the rule cannot judge the filter: the filter does
// not compile (bundle-compile-error reports that), or it has no result on an
// asset because it reads a field that the catalog does not have.
func (l *filterPlatformLint) selectsAnAsset(mql string) bool {
	if selects, ok := l.selects[mql]; ok {
		return selects
	}
	selects := l.runOnAssets(mql)
	l.selects[mql] = selects
	return selects
}

func (l *filterPlatformLint) runOnAssets(mql string) bool {
	code, err := mqlc.Compile(mql, nil, l.conf)
	if err != nil || code == nil || code.CodeV2 == nil {
		return true
	}
	for _, asset := range l.assets {
		if filterResult(code, l.conf, asset) != filterIsFalse {
			return true
		}
	}
	return false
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
