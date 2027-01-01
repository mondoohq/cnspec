// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"encoding/json"
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/forms"
)

// TestDescribeTargets checks every connector as search shows it:
// keys every agent accepts, secrets only named, options and required as
// the form has them.
func TestDescribeTargets(t *testing.T) {
	catalog := forms.Catalog(forms.Embedded())
	require.Greater(t, len(catalog), 100)
	key := regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)
	secrets := 0
	for _, c := range catalog {
		d := describeTarget(c)
		fields, _ := forms.Build(c)
		for _, sf := range scanFields(fields) {
			assert.Regexp(t, key, sf.key, c.Name)
			i := slices.IndexFunc(d.Fields, func(f targetField) bool { return f.Key == sf.key })
			if sf.field.Secret {
				secrets++
				assert.Negative(t, i, "%s: secret %q is described", c.Name, sf.key)
				assert.Contains(t, d.SecretInForm, sf.key)
				continue
			}
			require.GreaterOrEqual(t, i, 0, "%s: %q is missing", c.Name, sf.key)
			f := d.Fields[i]
			assert.Equal(t, sf.field.Required, f.Required, "%s.%s", c.Name, sf.key)
			if sf.field.Strict && len(sf.field.Options) > 0 {
				assert.Equal(t, sf.field.Options, f.Options)
				assert.True(t, f.Strict)
			}
			if sf.field.Kind == forms.KindBool {
				assert.Equal(t, "boolean", f.Type)
			}
		}
		// a secret appears only by its key, in secret_in_form: no field
		// details for it anywhere
		b, err := json.Marshal(d)
		require.NoError(t, err)
		for _, s := range d.SecretInForm {
			assert.NotContains(t, string(b), `"key":"`+s+`"`, "%s: %s", c.Name, s)
		}
	}
	assert.Positive(t, secrets, "the catalog has secret fields to leave out")
}

func TestSearchTargets(t *testing.T) {
	catalog := forms.Catalog(forms.Embedded())
	out, n := searchTargets(catalog, "ssh", "", 10)
	require.Positive(t, n)
	var res struct {
		Matches int
		Targets []target
	}
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	assert.Equal(t, "ssh", res.Targets[0].Name, "the exact name first")
	assert.Contains(t, res.Targets[0].SecretInForm, "password")
	for _, f := range res.Targets[0].Fields {
		assert.NotEqual(t, "password", f.Key)
	}

	_, all := searchTargets(catalog, "", "", 10)
	assert.Equal(t, len(catalog), all)
	out, _ = searchTargets(catalog, "", "", 10)
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	assert.Len(t, res.Targets, 10, "at most 10")

	out, n = searchTargets(catalog, "", "databases", 50)
	require.Positive(t, n)
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	for _, tg := range res.Targets {
		assert.Equal(t, "Databases", tg.Category)
	}
}

// TestToolListSize keeps the tool list small: 19 tools, named after the
// Mondoo Platform's MCP tools, in under 11.2 KB.
func TestToolListSize(t *testing.T) {
	reg, err := NewRegistry(Tools(forms.Catalog(forms.Embedded()), &fakeHost{})...)
	require.NoError(t, err)
	tools := reg.Tools()
	names := make([]string, len(tools))
	for i, tl := range tools {
		names[i] = tl.Name
	}
	assert.Equal(t, []string{"search", "scan", "findings", "query_details", "policy_details", "show", "query", "draft_check", "save_policy", "read_file", "requirements", "guide",
		"mql-compiler", "mql-schema-providers", "mql-schema-overview", "mql-schema-resource", "mql-schema-suggestion",
		"version", "close_cnspec"}, names)
	// without the hints, which are for the agent's program, not its model
	for i := range tools {
		tools[i].Annotations = Annotations{}
	}
	b, err := json.Marshal(tools)
	require.NoError(t, err)
	t.Logf("%d tools, %d bytes", len(tools), len(b))
	assert.Less(t, len(b), 11200)
}
