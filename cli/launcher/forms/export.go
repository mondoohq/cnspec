// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package forms

import "sort"

// Version of the exported document. Bump it on any change a reader could
// misread; adding keys does not need a bump.
const Version = 2

// Doc is every connector's form as data, for programs that render the forms
// themselves and run cnspec as a subprocess. It holds nothing read from the
// machine; picker values are resolved by whoever renders the form.
type Doc struct {
	Version    int             `json:"version"`
	Connectors []ConnectorForm `json:"connectors"`
}

// ConnectorForm is one connector's form.
type ConnectorForm struct {
	Provider string   `json:"provider"`
	Name     string   `json:"name"`
	Aliases  []string `json:"aliases,omitempty"`
	Short    string   `json:"short,omitempty"`
	Category string   `json:"category,omitempty"`
	// Curated is true when forms.yaml shaped the form.
	Curated bool    `json:"curated"`
	MinArgs uint    `json:"min_args"`
	MaxArgs uint    `json:"max_args"`
	Fields  []Field `json:"fields"`
}

// Export returns the forms of the embedded connectors, sorted by provider and
// connector name.
func Export() Doc {
	cs := Catalog(Embedded())
	doc := Doc{Version: Version, Connectors: make([]ConnectorForm, 0, len(cs))}
	for _, c := range cs {
		fields, curated := Build(c)
		if fields == nil {
			fields = []Field{}
		}
		doc.Connectors = append(doc.Connectors, ConnectorForm{
			Provider: c.Provider, Name: c.Name, Aliases: c.Aliases, Short: c.Short,
			Category: c.Category, Curated: curated, MinArgs: c.MinArgs, MaxArgs: c.MaxArgs,
			Fields: fields,
		})
	}
	sort.SliceStable(doc.Connectors, func(i, j int) bool {
		a, b := doc.Connectors[i], doc.Connectors[j]
		if a.Provider != b.Provider {
			return a.Provider < b.Provider
		}
		return a.Name < b.Name
	})
	return doc
}
