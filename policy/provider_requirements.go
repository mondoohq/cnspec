// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"maps"
	"path"
	"slices"

	"go.mondoo.com/mql/providers"
)

// A policy or a query pack names the providers it needs in `require`. A scan
// installs the providers of that list. So the list must have each provider
// that the MQL of the policy reads, and no provider that it does not read:
//
//	a provider is missing -> it is not installed, and a check does not compile
//	a provider is unused  -> it is downloaded for nothing
//
// Bundle.RequireMismatches compares the two for each policy of a compiled
// bundle. It reads the providers that the compile set on each query, filter
// and property (see query_providers.go).

// RequireMismatch says what is wrong with `require` of one policy. A query
// pack is a policy here, as in a bundle that is prepared for a scan.
type RequireMismatch struct {
	// PolicyMrn is the MRN of the policy or query pack.
	PolicyMrn string
	// Missing has the providers that the policy reads and does not require,
	// sorted by provider.
	Missing []*MissingProvider
	// Unused has the providers that the policy requires and does not read,
	// sorted.
	Unused []string
}

// MissingProvider is a provider that a policy reads and does not require.
type MissingProvider struct {
	// Provider is the name of the provider.
	Provider string
	// Mql is the first MQL of the policy that reads the provider.
	Mql string
}

// RequireMismatches compares `require` of each policy in the compiled bundle
// with the providers that the MQL of the policy reads. It returns an entry
// for each policy where the two differ, sorted by the MRN of the policy.
//
// The bundle must be compiled (Bundle.CompileExt): the compile sets, on each
// query, filter and property, the providers that its MQL reads, and this
// function only reads them. It compiles nothing. A query pack must be
// converted to a policy before the compile (Bundle.Prepare). MQL that was
// compiled before a query kept its providers has none, and adds nothing.
//
// The MQL of a policy is the MQL of its properties, of the filters of its
// groups, and of its checks, data queries and risk factors with their
// filters, properties and variants. A check that the policy only overrides,
// and the policies it depends on, belong to other policies.
func (p *Bundle) RequireMismatches() []*RequireMismatch {
	bundleMap := p.ToMap()
	reads := providerReads{queries: bundleMap.Queries}
	builtIn := providers.GetBuiltinProviderNames()
	res := []*RequireMismatch{}
	for _, mrn := range slices.Sorted(maps.Keys(bundleMap.Policies)) {
		policy := bundleMap.Policies[mrn]
		mismatch := requireMismatchOf(policy, reads.ofPolicy(policy), builtIn)
		if mismatch != nil {
			res = append(res, mismatch)
		}
	}
	return res
}

// requireMismatchOf compares `require` of a policy with the provider reads of
// its MQL. It returns nil when the two agree.
//
// A provider that the client has built in needs no entry in `require`, and an
// entry for it is not an error. Which providers are built in is not decided
// here: builtIn has the names that mql reports for this binary.
func requireMismatchOf(policy *Policy, reads []providerRead, builtIn []string) *RequireMismatch {
	required := requiredProviderNames(policy.Require)
	missing := missingProviders(reads, slices.Concat(required, builtIn))
	unused := unusedProviders(reads, required, builtIn)
	if len(missing) == 0 && len(unused) == 0 {
		return nil
	}
	return &RequireMismatch{PolicyMrn: policy.Mrn, Missing: missing, Unused: unused}
}

// requiredProviderNames returns the names of the providers in `require`. A
// requirement names its provider, or it has the ID of the provider.
func requiredProviderNames(require []*Requirement) []string {
	var res []string
	for _, r := range require {
		name := r.Provider
		if name == "" && r.Id != "" {
			name = path.Base(r.Id)
		}
		if name != "" {
			res = append(res, name)
		}
	}
	return res
}

// missingProviders returns the providers of the reads that are not
// available, sorted and without duplicates. Each one has the MQL of the first
// read that needs it. The available providers are the required ones and the
// ones that the client has built in.
func missingProviders(reads []providerRead, available []string) []*MissingProvider {
	byProvider := map[string]*MissingProvider{}
	for _, read := range reads {
		if slices.Contains(available, read.provider) {
			continue
		}
		if _, ok := byProvider[read.provider]; !ok {
			byProvider[read.provider] = &MissingProvider{Provider: read.provider, Mql: read.mql}
		}
	}

	var res []*MissingProvider
	for _, name := range slices.Sorted(maps.Keys(byProvider)) {
		res = append(res, byProvider[name])
	}
	return res
}

// unusedProviders returns the required providers that no read needs, sorted.
// A built-in provider does not count, as a read or as an entry of `require`.
//
// A policy that reads only built-in providers has no unused provider. Such a
// policy needs no provider, and the bundle linter still wants a `require`
// list for each policy (policy-missing-require). So its list names the
// provider of the assets it is for, and that is not an error.
func unusedProviders(reads []providerRead, required []string, builtIn []string) []string {
	used := map[string]struct{}{}
	for _, read := range reads {
		if !slices.Contains(builtIn, read.provider) {
			used[read.provider] = struct{}{}
		}
	}
	if len(used) == 0 {
		return nil
	}

	unused := map[string]struct{}{}
	for _, name := range required {
		if _, ok := used[name]; !ok && !slices.Contains(builtIn, name) {
			unused[name] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(unused))
}

// providerRead is one provider that MQL of a policy reads.
type providerRead struct {
	// provider is the name of the provider.
	provider string
	// mql is the MQL that reads it.
	mql string
}

// providerReads collects the provider reads of the MQL of a policy. It reads
// the providers that the compile set on each query, filter and property.
type providerReads struct {
	// queries are the queries of the bundle by MRN.
	queries map[string]*Mquery
}

func (r providerReads) ofPolicy(policy *Policy) []providerRead {
	res := r.ofProps(policy.Props)
	for _, group := range policy.Groups {
		res = append(res, r.ofGroup(group)...)
	}
	for _, risk := range policy.RiskFactors {
		res = append(res, r.ofRiskFactor(risk)...)
	}
	return res
}

func (r providerReads) ofGroup(group *PolicyGroup) []providerRead {
	res := r.ofFilters(group.Filters)
	for _, query := range slices.Concat(group.Checks, group.Queries) {
		res = append(res, r.ofGroupEntry(query, group.Type)...)
	}
	return res
}

// ofGroupEntry returns the reads of a check or data query of a group. The
// entry refers to a query of the bundle, or it defines the query itself. An
// override counts only with the MQL that the override itself has: the check
// that it changes belongs to another policy.
func (r providerReads) ofGroupEntry(entry *Mquery, groupType GroupType) []providerRead {
	if IsOverrideEntry(entry.Action, groupType) {
		return r.ofQuery(entry)
	}
	return r.ofQuery(r.withBundleQuery(entry))
}

// withBundleQuery returns the entry of a group, merged with the query of the
// bundle it refers to. Without a query in the bundle, the entry is the query.
func (r providerReads) withBundleQuery(entry *Mquery) *Mquery {
	base := r.queries[entry.Mrn]
	if base == nil {
		return entry
	}
	return entry.Merge(base)
}

func (r providerReads) ofRiskFactor(risk *RiskFactor) []providerRead {
	res := r.ofFilters(risk.Filters)
	for _, query := range slices.Concat(risk.Checks, risk.Queries) {
		res = append(res, r.ofQuery(query)...)
	}
	return res
}

// ofQuery returns the reads of a query: of its filters and properties, and of
// its MQL or, for a query with variants, of each variant once.
func (r providerReads) ofQuery(query *Mquery) []providerRead {
	return r.ofQueryOnce(query, map[string]struct{}{})
}

func (r providerReads) ofQueryOnce(query *Mquery, seen map[string]struct{}) []providerRead {
	res := r.ofFilters(query.Filters)
	res = append(res, r.ofProps(query.Props)...)
	if len(query.Variants) == 0 {
		return append(res, readsOfMql(query.Providers, query.Mql)...)
	}
	for _, ref := range query.Variants {
		if _, ok := seen[ref.Mrn]; ok {
			continue
		}
		seen[ref.Mrn] = struct{}{}
		if variant := r.queries[ref.Mrn]; variant != nil {
			res = append(res, r.ofQueryOnce(variant, seen)...)
		}
	}
	return res
}

// ofFilters returns the reads of the filters, in the order of their code IDs.
func (r providerReads) ofFilters(filters *Filters) []providerRead {
	var res []providerRead
	for _, codeID := range slices.Sorted(maps.Keys(filters.GetItems())) {
		filter := filters.Items[codeID]
		res = append(res, readsOfMql(filter.Providers, filter.Mql)...)
	}
	return res
}

func (r providerReads) ofProps(props []*Property) []providerRead {
	var res []providerRead
	for _, prop := range props {
		res = append(res, readsOfMql(prop.Providers, prop.Mql)...)
	}
	return res
}

// readsOfMql returns one read for each provider that compiled MQL reads.
//
// An object without MQL of its own reads nothing, also when it has
// providers: an override that only changes the impact of a check of the same
// bundle has the code ID and the providers of that check, and the check
// belongs to another policy.
func readsOfMql(providers []string, mql string) []providerRead {
	if mql == "" {
		return nil
	}

	var res []providerRead
	for _, provider := range providers {
		res = append(res, providerRead{provider: provider, mql: mql})
	}
	return res
}
