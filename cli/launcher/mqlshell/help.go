// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package mqlshell

import (
	"slices"
	"sort"
	"strings"

	"go.mondoo.com/mql"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
	"go.mondoo.com/mql/types"
)

// What cnspec shell's help and help <resource> list, for `/help mql` and
// `/help <resource>`.

// HelpEntry is a resource, field or method: its name, title, maturity
// label ("deprecated", "experimental") and, for a field, its type.
type HelpEntry struct {
	Name, Title, Label, Type string
}

// Resources lists the schema's resources by name, as cnspec shell's help
// does, without private ones.
func Resources(schema resources.ResourcesSchema) []HelpEntry {
	var out []HelpEntry
	for name, r := range schema.AllResources() {
		if r.Private {
			continue
		}
		out = append(out, HelpEntry{Name: name, Title: r.Title, Label: resources.MaturityLabel(r.Maturity)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ResourceHelp is a resource as help <resource> shows it.
type ResourceHelp struct {
	Name, Title, Label string
	// ListOf names the resource a list resource holds, e.g. user for users
	ListOf  string
	Fields  []HelpEntry
	Methods []HelpEntry // what a list or value offers beyond its fields
}

// Resource is the help for a resource, or a path to one through fields,
// such as users.groups: the resource the last name reaches.
func Resource(schema resources.ResourcesSchema, path string) (ResourceHelp, bool) {
	all := schema.AllResources()
	path = strings.Trim(strings.TrimSpace(path), ".")
	if path == "" {
		return ResourceHelp{}, false
	}
	name, info := path, all[path]
	if info == nil { // walk the fields: users.groups is user's groups
		parts := strings.Split(path, ".")
		name, info = parts[0], all[parts[0]]
		for _, p := range parts[1:] {
			if info == nil {
				return ResourceHelp{}, false
			}
			f := info.Fields[p]
			if f == nil && info.ListType != "" { // a list's items have it
				if item := all[listOf(info)]; item != nil {
					f = item.Fields[p]
				}
			}
			if f == nil {
				return ResourceHelp{}, false
			}
			t := types.Type(f.Type)
			for t.IsArray() {
				t = t.Child()
			}
			if !t.IsResource() {
				return ResourceHelp{}, false
			}
			name = t.ResourceName()
			info = all[name]
		}
	}
	if info == nil {
		return ResourceHelp{}, false
	}
	h := ResourceHelp{Name: name, Title: info.Title, Label: resources.MaturityLabel(info.Maturity), ListOf: listOf(info)}
	for _, f := range info.Fields {
		if f.IsPrivate {
			continue
		}
		h.Fields = append(h.Fields, HelpEntry{Name: f.Name, Title: f.Title,
			Label: resources.MaturityLabel(resources.EffectiveFieldMaturity(info, f)), Type: types.Type(f.Type).Label()})
	}
	sort.Slice(h.Fields, func(i, j int) bool { return h.Fields[i].Name < h.Fields[j].Name })
	// the methods: what completion offers after "name." beyond the fields
	for _, s := range CompleteWith(mqlc.NewConfig(schema, mql.DefaultFeatures), name+".") {
		if !slices.ContainsFunc(h.Fields, func(e HelpEntry) bool { return e.Name == s.Text }) {
			h.Methods = append(h.Methods, HelpEntry{Name: s.Text, Title: s.Description})
		}
	}
	return h, true
}

// listOf is the resource a list resource holds, or "".
func listOf(info *resources.ResourceInfo) string {
	if info.ListType == "" {
		return ""
	}
	return types.Type(info.ListType).ResourceName()
}
