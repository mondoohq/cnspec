// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package forms

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
)

// A name in forms.yaml that the connector does not declare is silently
// ignored at runtime, so it is caught here instead.
func TestSpecNamesRealFlags(t *testing.T) {
	catalog := Catalog(Embedded())
	known := map[string]bool{}
	for _, c := range catalog {
		known[c.Name] = true
		known[c.Provider] = true
	}

	for name, spec := range Specs().Connectors {
		c, err := Lookup(catalog, name)
		if !assert.NoError(t, err, "forms.yaml names an unknown connector") {
			continue
		}
		flags := map[string]bool{}
		for _, fl := range c.Flags {
			flags[fl.Long] = true
		}
		if len(c.Discovery) > 0 {
			flags["discover"] = true
		}
		var names []string
		for _, l := range [][]string{spec.Target, spec.Credential, spec.Secret, spec.NotSecret, spec.Hide} {
			names = append(names, l...)
		}
		for _, m := range []map[string]string{spec.Labels, spec.Sources} {
			for k := range m {
				names = append(names, k)
			}
		}
		for _, m := range []map[string][]string{spec.Choices, spec.ShowIf} {
			for k := range m {
				names = append(names, k)
			}
		}
		for _, n := range names {
			assert.True(t, flags[n], "%s: --%s is not a flag of this connector", name, n)
		}

		for flag, when := range spec.ShowIf {
			require.NotEmpty(t, spec.Positional, "%s: show_if on --%s needs a positional", name, flag)
			if opts := spec.Positional[0].Options; len(opts) > 0 {
				for _, w := range when {
					assert.Contains(t, opts, w, "%s: show_if on --%s", name, flag)
				}
			}
		}
		for _, p := range spec.Positional {
			assert.NotEmpty(t, p.Label, name)
			assert.Equal(t, p.Special != "", p.Env != "", "%s: %q: a special value needs an env variable, and only a special one has one", name, p.Label)
			if p.Source != "" {
				assert.Contains(t, Sources, p.Source, name)
			}
		}
		for _, src := range spec.Sources {
			assert.Contains(t, Sources, src, name)
		}
	}

	// Providers newer than the snapshot, categorized ahead so an installed
	// one lands in the right place.
	unreleased := map[string]bool{"fastly": true, "meraki": true}
	for old := range Specs().Renamed {
		unreleased[old] = true // older than the snapshot: installed ones only
	}
	for cat, names := range Specs().Categories {
		assert.Contains(t, CategoryOrder, cat)
		for _, n := range names {
			assert.True(t, known[n] || unreleased[n], "category %q lists unknown %q", cat, n)
		}
	}
}

// An emit key that names no option would silently emit nothing.
func TestEmitNamesOptions(t *testing.T) {
	for name, spec := range Specs().Connectors {
		for _, p := range spec.Positional {
			for opt := range p.Emit {
				assert.Contains(t, p.Options, opt, "%s: emit names an option %q that %q does not offer", name, opt, p.Label)
			}
		}
	}
}

func TestBuild(t *testing.T) {
	catalog := Catalog(Embedded())

	k8s, err := Lookup(catalog, "kubernetes")
	require.NoError(t, err)
	fields, curated := Build(k8s)
	require.True(t, curated)
	assert.Equal(t, "what to scan", fields[0].Label)
	assert.Equal(t, KindChoice, fields[0].Kind)
	assert.True(t, fields[0].Strict)
	ctx := fields[slices.IndexFunc(fields, func(f Field) bool { return f.Flag == "context" })]
	assert.Equal(t, "cluster", ctx.Label)
	assert.Equal(t, "k8s.context", ctx.Source)
	assert.Equal(t, []string{"live cluster"}, ctx.ShowIf)
	assert.Equal(t, 0, ctx.DependsOn)

	ssh, err := Lookup(catalog, "ssh")
	require.NoError(t, err)
	fields, _ = Build(ssh)
	pw := fields[slices.IndexFunc(fields, func(f Field) bool { return f.Flag == "password" })]
	assert.True(t, pw.Secret)
	assert.Equal(t, SectionCredential, pw.Section)

	for i := 1; i < len(fields); i++ {
		assert.LessOrEqual(t, sectionOrder[fields[i-1].Section], sectionOrder[fields[i].Section], "sections are in order")
	}
}

// Specs returns the overrides from forms.yaml.
func Specs() Overrides { return overrides }

// An old provider lands in its category; next to the one that replaced it,
// only the new one is listed.
func TestRenamedProviders(t *testing.T) {
	old := func(name, desc string) *plugin.Provider {
		return &plugin.Provider{Name: name, Version: "13.0.0",
			Connectors: []plugin.Connector{{Name: name, Use: name, Short: desc}}}
	}
	alone := Catalog([]*plugin.Provider{old("anthropic", "an Anthropic AI platform account"), old("clickhouse", "a ClickHouse server")})
	cats := map[string]string{}
	for _, c := range alone {
		cats[c.Name] = c.Category
	}
	assert.Equal(t, map[string]string{"anthropic": "AI & LLM", "clickhouse": "Databases"}, cats)

	both := Catalog(Embedded(), []*plugin.Provider{old("anthropic", "old"), old("clickhouse", "old")})
	var names []string
	for _, c := range both {
		names = append(names, c.Provider)
	}
	assert.NotContains(t, names, "anthropic")
	assert.NotContains(t, names, "clickhouse")
	assert.Contains(t, names, "claude")
	assert.Contains(t, names, "clickhousedb")
	for old, renamed := range Specs().Renamed {
		assert.NotEqual(t, old, renamed)
	}
}

var updateGolden = flag.Bool("update", false, "write the golden file")

// The forms of a few connectors, as other programs read them through Build.
func TestBuildGolden(t *testing.T) {
	catalog := Catalog(Embedded())
	type form struct {
		Provider, Name   string
		Aliases          []string
		Short, Category  string
		MinArgs, MaxArgs uint
		Curated          bool
		Fields           []Field
	}
	var out []form
	for _, name := range []string{"local", "ssh", "aws", "github", "k8s"} {
		c, err := Lookup(catalog, name)
		require.NoError(t, err)
		fields, curated := Build(c)
		out = append(out, form{c.Provider, c.Name, c.Aliases, c.Short, c.Category, c.MinArgs, c.MaxArgs, curated, fields})
	}
	got, err := json.MarshalIndent(out, "", "  ")
	require.NoError(t, err)
	path := filepath.Join("testdata", "build.golden.json")
	if *updateGolden {
		require.NoError(t, os.MkdirAll("testdata", 0o755))
		require.NoError(t, os.WriteFile(path, append(got, '\n'), 0o644))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(got))
}
