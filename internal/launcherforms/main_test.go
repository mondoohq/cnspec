// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var update = flag.Bool("update", false, "rewrite testdata/forms.golden.json")

// goldenConnectors keeps the golden file small while covering positional
// selectors, show_if, pickers, secrets and a special env-only field.
var goldenConnectors = []string{"aws", "docker", "gcp", "k8s", "ssh"}

// TestExport checks the document programs running cnspec as a subprocess
// read: the shape of every connector, and the exact forms of a few.
func TestExport(t *testing.T) {
	out := filepath.Join(t.TempDir(), "forms.json")
	require.NoError(t, run(out))
	raw, err := os.ReadFile(out)
	require.NoError(t, err)

	var doc struct {
		Version    int              `json:"version"`
		Connectors []map[string]any `json:"connectors"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	assert.Equal(t, 2, doc.Version)
	require.NotEmpty(t, doc.Connectors)

	var golden []map[string]any
	for _, c := range doc.Connectors {
		for _, k := range []string{"provider", "name", "curated", "min_args", "max_args", "fields"} {
			assert.Contains(t, c, k, c["name"])
		}
		for _, f := range c["fields"].([]any) {
			for _, k := range []string{"label", "pos", "kind", "depends_on"} {
				assert.Contains(t, f, k, c["name"])
			}
		}
		if slices.Contains(goldenConnectors, c["name"].(string)) {
			golden = append(golden, c)
		}
	}

	got, err := json.MarshalIndent(golden, "", "  ")
	require.NoError(t, err)
	path := filepath.Join("testdata", "forms.golden.json")
	if *update {
		require.NoError(t, os.WriteFile(path, append(got, '\n'), 0o644))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(got), "run with -update to accept the change")
}
