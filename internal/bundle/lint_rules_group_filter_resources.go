// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"fmt"
	"strings"

	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
)

// GroupFilterNonCoreResourceRuleID is for a group filter that reads a
// resource other than asset and the resources of the core provider.
const GroupFilterNonCoreResourceRuleID = "group-filter-non-core-resource"

// lintGroupFilterResources reports each group filter that reads a resource
// other than asset and the resources of the core provider.
//
// A client runs the group filters first, before the filters of the checks
// and queries in the group, and it runs them on every asset. Each client has
// the core provider built in. So a group filter that reads only core
// resources needs no provider install. A group filter that reads the
// resources of another provider makes each client install that provider.
//
// asset is allowed with all of its fields, also with the fields that another
// provider adds to it (for example asset.cpes of the os provider).
//
// The group filters are the filters of the policy groups, of the query packs
// and of the query pack groups. A query pack becomes a policy for a scan, and
// its filters become the filters of a group.
//
// The rule compiles each group filter a second time, with a schema that has
// only the allowed resources. A filter that compiles with the full schema and
// fails with the limited schema reads another resource. The rule reports the
// message of the compiler.
func lintGroupFilterResources(conf mqlc.CompilerConfig, filename string, b *Bundle) []*Entry {
	limited := conf
	limited.Schema = coreSchema{conf.Schema}

	var entries []*Entry
	for _, block := range groupFilterBlocksOf(b) {
		for _, mql := range block.mql {
			problem := nonCoreResourceIn(mql, conf, limited)
			if problem == "" {
				continue
			}
			entries = append(entries, &Entry{
				RuleID: GroupFilterNonCoreResourceRuleID,
				Level:  LevelWarning,
				Message: fmt.Sprintf("%s has a group filter that reads a resource other than asset and the resources of the core provider: %s (in: %s). "+
					"A client runs each group filter on every asset, so a group filter must not need a provider install. "+
					"Keep the conditions on the asset in the group filter, and move the other conditions to the filters of the checks and queries.",
					block.owner, problem, strings.Join(strings.Fields(mql), " ")),
				Location: []Location{{File: filename, Line: block.line, Column: block.column}},
			})
		}
	}
	return entries
}

// nonCoreResourceIn returns the message of the compiler when the filter
// compiles with conf and does not compile with limited. It returns "" for
// each other filter. A filter that does not compile with conf either is left
// to bundle-compile-error.
func nonCoreResourceIn(mql string, conf mqlc.CompilerConfig, limited mqlc.CompilerConfig) string {
	_, err := mqlc.Compile(mql, nil, limited)
	if err == nil {
		return ""
	}
	if _, plainErr := mqlc.Compile(mql, nil, conf); plainErr != nil {
		return ""
	}
	return strings.ReplaceAll(err.Error(), "failed to compile: ", "")
}

// groupFilterBlocksOf returns the `filters:` block of each policy group, of
// each query pack and of each query pack group.
func groupFilterBlocksOf(b *Bundle) []filterBlock {
	var blocks []filterBlock
	for _, p := range b.Policies {
		policy := fmt.Sprintf("policy '%s'", policyDisplayID(p))
		for i, group := range p.Groups {
			blocks = appendBlock(blocks, fmt.Sprintf("%s %s", policy, groupDisplay(group.Uid, group.Title, i)), group.Filters)
		}
	}
	for _, pack := range b.Packs {
		queryPack := fmt.Sprintf("query pack '%s'", queryPackDisplayID(pack))
		blocks = appendBlock(blocks, queryPack, pack.Filters)
		for i, group := range pack.Groups {
			blocks = appendBlock(blocks, fmt.Sprintf("%s %s", queryPack, groupDisplay(group.Uid, group.Title, i)), group.Filters)
		}
	}
	return blocks
}

// coreSchema is a schema that has only asset and the resources of the core
// provider. It looks up each resource in the full schema, and hides each
// resource that is not allowed.
type coreSchema struct {
	resources.ResourcesSchema
}

func (s coreSchema) Lookup(resource string) *resources.ResourceInfo {
	info := s.ResourcesSchema.Lookup(resource)
	if !isCoreResource(info) {
		return nil
	}
	return info
}

func (s coreSchema) LookupField(resource string, field string) (*resources.ResourceInfo, *resources.Field) {
	info, f := s.ResourcesSchema.LookupField(resource, field)
	if !isCoreResource(info) {
		return nil, nil
	}
	return info, f
}

func (s coreSchema) AllResources() map[string]*resources.ResourceInfo {
	res := map[string]*resources.ResourceInfo{}
	for name, info := range s.ResourcesSchema.AllResources() {
		if isCoreResource(info) {
			res[name] = info
		}
	}
	return res
}

// isCoreResource reports if the resource belongs to the core provider. asset
// is a core resource. A field that another provider adds to asset is a field
// of that core resource, so the field is allowed too.
func isCoreResource(info *resources.ResourceInfo) bool {
	return info != nil && info.Provider == providers.BuiltinCoreID
}
