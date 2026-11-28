// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLintPropertyPrompts_Pass(t *testing.T) {
	results, err := Lint(schema, testLintOptions, "./testdata/pass-property-prompts.mql.yaml")
	require.NoError(t, err)
	for _, e := range results.Entries {
		t.Errorf("unexpected entry %s: %s", e.RuleID, e.Message)
	}
}

func TestLintPropertyPrompts_Fail(t *testing.T) {
	results, err := Lint(schema, testLintOptions, "./testdata/fail-property-prompts.mql.yaml")
	require.NoError(t, err)

	got := map[string][]string{}
	for _, e := range results.Entries {
		assert.Equal(t, LevelError, e.Level, e.Message)
		got[e.RuleID] = append(got[e.RuleID], e.Message)
	}

	prefix := "property '%s' of query 'bad-prompts-check': "
	want := map[string][]string{
		PropertyPromptQuestionRuleID: {
			fmt.Sprintf(prefix, "noQuestion") + "the prompt has no question",
		},
		PropertyPromptKindRuleID: {
			fmt.Sprintf(prefix, "wrongKind") + "kind hostname_list needs an array of strings, but the property's MQL returns string",
		},
		PropertyPromptDefaultRuleID: {
			fmt.Sprintf(prefix, "requiredWithDefault") + `the property is required, so its MQL must return the empty value "", which means not decided`,
			fmt.Sprintf(prefix, "badDefault") + `the default is not a valid value: "ntp" is not one of the allowed values; give a valid default or set required`,
		},
		PropertyPromptValidationRuleID: {
			fmt.Sprintf(prefix, "badPattern") + "validation pattern is not a valid RE2 expression: error parsing regexp: invalid or unsupported Perl syntax: `(?=`",
		},
		PropertyPromptSuggestionRuleID: {
			fmt.Sprintf(prefix, "badSuggestions") + `suggestion 'Upper case' is not a valid value: item 1: "Root" does not match the pattern "[a-z]+"`,
			fmt.Sprintf(prefix, "badSuggestions") + "suggestion 2 has no label",
			fmt.Sprintf(prefix, "badSuggestions") + "2 suggestions are recommended, at most one may be",
		},
	}
	assert.Equal(t, want, got)
}

func TestLintPropertyPrompts_HelpAndQuestionLength(t *testing.T) {
	long := make([]byte, MaxPropertyPromptHelpLength+1)
	for i := range long {
		long[i] = 'a'
	}
	b := &Bundle{Queries: []*Mquery{{
		Uid: "q",
		Props: []*Property{{
			Uid: "p",
			Mql: `return ""`,
			Prompt: &PropertyPrompt{
				Question: string(long[:MaxPropertyPromptQuestionLength+1]),
				Help:     string(long),
				Kind:     1, // string
				Required: true,
			},
		}},
	}}}
	entries := lintPropertyPrompts(newConf(schema), "test.mql.yaml", b)
	require.Len(t, entries, 2)
	assert.Equal(t, PropertyPromptQuestionRuleID, entries[0].RuleID)
	assert.Contains(t, entries[0].Message, "301 characters, at most 300")
	assert.Equal(t, PropertyPromptHelpRuleID, entries[1].RuleID)
	assert.Contains(t, entries[1].Message, "1001 characters, at most 1000")
}

// cnspec bundle fmt keeps prompts and secrets, and leaves a remediation
// without secrets in the form it was written in.
func TestFormatBundle_PropertyPrompts(t *testing.T) {
	data, err := os.ReadFile("./testdata/pass-property-prompts.mql.yaml")
	require.NoError(t, err)

	b, err := ParseYaml(data)
	require.NoError(t, err)
	formatted, err := FormatBundle(b, false)
	require.NoError(t, err)

	again, err := ParseYaml(formatted)
	require.NoError(t, err)
	reformatted, err := FormatBundle(again, false)
	require.NoError(t, err)
	assert.Equal(t, string(formatted), string(reformatted))

	out := string(formatted)
	assert.Contains(t, out, `
        prompt:
          question: Which NTP servers or pools should this host synchronize time with?
          kind: hostname_list
          required: true
          validation:
            min_items: 1
            max_items: 8
          suggestions:
            - value:
                - ntp.ubuntu.com
              label: Ubuntu NTP service
              recommended: true
`)
	assert.Contains(t, out, `
      remediation:
        items:
          - id: bash
            desc: Write a drop-in with the chosen sources and reload chrony.
        secrets:
          - format: opaque
            question: Which symmetric key authenticates the time sources?
            name: chronyKey
`)

	prompt := again.Queries[0].Props[0].Prompt
	require.NotNil(t, prompt)
	assert.Equal(t, []string{"0.pool.ntp.org", "1.pool.ntp.org", "2.pool.ntp.org"}, prompt.Suggestions[1].Value)
	assert.Equal(t, "server", again.Queries[0].Props[1].Prompt.Validation.Values[0])
}

func TestRemediationEncoding_ListFormWithoutSecrets(t *testing.T) {
	b, err := ParseYaml([]byte(`
queries:
  - uid: q
    title: Q
    mql: asset.name != ""
    docs:
      remediation:
        - id: bash
          desc: do it
`))
	require.NoError(t, err)
	formatted, err := FormatBundle(b, false)
	require.NoError(t, err)
	assert.Contains(t, string(formatted), `
      remediation:
        - id: bash
          desc: do it
`)
}
