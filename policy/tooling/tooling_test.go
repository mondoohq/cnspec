// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package tooling

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
)

func TestBundleFormattedYaml(t *testing.T) {
	bundleStr := `
  owner_mrn: //test.sth
  policies:
  - uid: policy1
    groups:
    - filters: "true"
      checks:
      - uid: check-1
        mql: 1 == 2
      - uid: check-2
        mql: failme.name != ""
      queries:
      - uid: query-1
        mql: 1 == 1
      - mql: failme.name
        uid: query-2
`

	bundle, err := policy.BundleFromYAML([]byte(bundleStr))
	require.NoError(t, err)
	require.NotNil(t, bundle)

	data, err := bundle.ToYAML()
	require.NoError(t, err)

	formatted, err := Format(data)
	require.NoError(t, err)

	expectedStr := `owner_mrn: //test.sth
policies:
  - uid: policy1
    groups:
      - filters: "true"
        checks:
          - uid: check-1
            mql: 1 == 2
          - uid: check-2
            mql: failme.name != ""
        queries:
          - uid: query-1
            mql: 1 == 1
          - uid: query-2
            mql: failme.name
`
	require.Equal(t, expectedStr, string(formatted))
}

func TestParseCodeBlocks(t *testing.T) {
	md := "Disable the module.\n\n```bash\nmodprobe -r cramfs\n```\n\nThen confirm:\n\n~~~\nlsmod | grep cramfs\n~~~\n"
	require.Equal(t, []CodeBlock{
		{Lang: "bash", Code: "modprobe -r cramfs\n"},
		{Code: "lsmod | grep cramfs\n"},
	}, ParseCodeBlocks(md))

	require.Empty(t, ParseCodeBlocks("modprobe -r cramfs\n"), "a text without a fence has no code blocks")
}

// A list entry without content is an error that says where it is.
func TestNullEntries(t *testing.T) {
	for doc, path := range map[string]string{
		"policies:\n  -\n":       "policies[0]",
		"queries: [null]":        "queries[0]",
		"packs: [{groups: [~]}]": "packs[0].groups[0]",
		"queries: [{uid: q, mql: 'a =='}]\npolicies: [{uid: p, groups: [{policies: [null]}]}]": "policies[0].groups[0].policies[0]",
		"queries: [{uid: q, mql: '1 == 1', filters: [null]}]":                                  "queries[0].filters.items[0]",
		"queries: [{uid: q, mql: '1 == 1', filters: ['true', null]}]":                          "queries[0].filters.items[1]",
		"policies: [{uid: p, groups: [{filters: [{mql: 'true'}, ~]}]}]":                        "policies[0].groups[0].filters.items[1]",
	} {
		_, err := Format([]byte(doc))
		require.EqualError(t, err, path+" is null")

		entries := Lint(nil, "test.mql.yaml", []byte(doc), LintOptions{})
		require.Len(t, entries, 1)
		require.Contains(t, entries[0].Message, path+" is null")
	}
}
