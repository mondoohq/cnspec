// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"fmt"
	"path"
	"slices"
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
// fails with the limited schema reads another resource. The limited schema
// keeps the resources that it hides, and the finding names them.
func lintGroupFilterResources(conf mqlc.CompilerConfig, filename string, b *Bundle) []*Entry {
	var entries []*Entry
	for _, block := range groupFilterBlocksOf(b) {
		for _, mql := range block.mql {
			reads := nonCoreResourcesIn(mql, conf)
			if len(reads) == 0 {
				continue
			}
			entries = append(entries, &Entry{
				RuleID: GroupFilterNonCoreResourceRuleID,
				Level:  LevelWarning,
				Message: fmt.Sprintf("%s has a group filter that reads %s. "+
					"A group filter runs on every asset, so it must use only asset and the other core resources that each client has built in. "+
					"Keep the asset conditions in the group filter, and move the other conditions to the filters of the checks and queries. "+
					"Filter: %s",
					block.owner, strings.Join(reads, ", "), strings.Join(strings.Fields(mql), " ")),
				Location: []Location{{File: filename, Line: block.line, Column: block.column}},
			})
		}
	}
	return entries
}

// nonCoreResourcesIn returns the resources that the limited schema hid when
// the filter compiles with conf and does not compile with the limited
// schema: "file (os provider)". It returns nothing for each other filter. A
// filter that does not compile with conf either is left to
// bundle-compile-error.
func nonCoreResourcesIn(mql string, conf mqlc.CompilerConfig) []string {
	schema := &coreSchema{ResourcesSchema: conf.Schema}
	limited := conf
	limited.Schema = schema
	if _, err := mqlc.Compile(mql, nil, limited); err == nil {
		return nil
	}
	if _, err := mqlc.Compile(mql, nil, conf); err != nil {
		return nil
	}
	return schema.hidden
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
// resource that is not allowed. hidden has each resource that a lookup hid,
// with its provider: "file (os provider)".
type coreSchema struct {
	resources.ResourcesSchema
	hidden []string
}

func (s *coreSchema) Lookup(resource string) *resources.ResourceInfo {
	info := s.ResourcesSchema.Lookup(resource)
	if !s.allowed(info) {
		return nil
	}
	return info
}

func (s *coreSchema) LookupField(resource string, field string) (*resources.ResourceInfo, *resources.Field) {
	info, f := s.ResourcesSchema.LookupField(resource, field)
	if !s.allowed(info) {
		return nil, nil
	}
	return info, f
}

func (s *coreSchema) AllResources() map[string]*resources.ResourceInfo {
	res := map[string]*resources.ResourceInfo{}
	for name, info := range s.ResourcesSchema.AllResources() {
		if isCoreResource(info) {
			res[name] = info
		}
	}
	return res
}

// allowed reports if a group filter may read the resource. It adds a
// resource of another provider to hidden. A namespace node, such as gcp in
// front of gcp.project, has no provider, so only its name is added.
func (s *coreSchema) allowed(info *resources.ResourceInfo) bool {
	if info == nil {
		return false
	}
	if isCoreResource(info) {
		return true
	}
	read := info.Id
	if info.Provider != "" {
		read = fmt.Sprintf("%s (%s provider)", info.Id, path.Base(info.Provider))
	}
	if !slices.Contains(s.hidden, read) {
		s.hidden = append(s.hidden, read)
	}
	return false
}

// isCoreResource reports if the resource belongs to the core provider. asset
// is a core resource. A field that another provider adds to asset is a field
// of that core resource, so the field is allowed too.
func isCoreResource(info *resources.ResourceInfo) bool {
	return info != nil && info.Provider == providers.BuiltinCoreID
}
