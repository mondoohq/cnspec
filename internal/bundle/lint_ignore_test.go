// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The file has five policies:
//   - ignores-missing: an ignore on the policy drops its missing provider and
//     keeps its unused provider, which is another rule.
//   - next-policy: the same missing provider, without an ignore, stays.
//   - ignores-in-require: a line comment and a head comment on two entries of
//     require drop their unused providers.
//   - two-ignores: two ignores on one policy drop one finding each.
//   - invalid-and-unused-ignores: an ignore without a reason and one with an
//     unknown rule drop nothing, and an ignore that matches nothing is unused.
func TestLintIgnore(t *testing.T) {
	file, err := filepath.Abs("./testdata/lint-ignore.mql.yaml")
	require.NoError(t, err)

	results, err := Lint(schema, testLintOptions, file)
	require.NoError(t, err)

	assert.Equal(t, []*Entry{
		{
			RuleID:   RequireUnusedProviderRuleID,
			Level:    LevelWarning,
			Message:  "policy 'ignores-missing' requires the provider aws and reads none of its resources",
			Location: []Location{{File: file, Line: 11, Column: 5}},
		},
		{
			RuleID:   RequireMissingProviderRuleID,
			Level:    LevelError,
			Message:  "policy 'invalid-and-unused-ignores' reads resources of the provider os, which is not in its `require` list, for example in: service(\"sshd\").installed",
			Location: []Location{{File: file, Line: 82, Column: 3}},
		},
		{
			RuleID:   RequireMissingProviderRuleID,
			Level:    LevelError,
			Message:  "policy 'next-policy' reads resources of the provider os, which is not in its `require` list, for example in: service(\"sshd\").installed",
			Location: []Location{{File: file, Line: 22, Column: 3}},
		},
		{
			RuleID:   LintIgnoreInvalidRuleID,
			Level:    LevelWarning,
			Message:  "'# lint:ignore require-missing-provider' drops no finding: it has no reason. Use '# lint:ignore <rule-id> <reason>'",
			Location: []Location{{File: file, Line: 82, Column: 1}},
		},
		{
			RuleID:   LintIgnoreInvalidRuleID,
			Level:    LevelWarning,
			Message:  "'# lint:ignore no-such-rule the rule does not exist' drops no finding: the rule no-such-rule does not exist. Use '# lint:ignore <rule-id> <reason>'",
			Location: []Location{{File: file, Line: 82, Column: 1}},
		},
		{
			RuleID:   LintIgnoreUnusedRuleID,
			Level:    LevelWarning,
			Message:  "'lint:ignore query-title-too-long' drops no finding. Remove it",
			Location: []Location{{File: file, Line: 82, Column: 1}},
		},
	}, results.Entries)
}

// A finding of the whole file is on line 1. Only an ignore at the top of the
// file drops it. The same ignore on a policy drops nothing.
func TestLintIgnore_WholeFile(t *testing.T) {
	file, err := filepath.Abs("./testdata/lint-ignore-whole-file.mql.yaml")
	require.NoError(t, err)

	results, err := Lint(schema, testLintOptions, file)
	require.NoError(t, err)

	assert.Equal(t, []*Entry{
		{
			RuleID:   LintIgnoreUnusedRuleID,
			Level:    LevelWarning,
			Message:  "'lint:ignore bundle-unknown-field' drops no finding. Remove it",
			Location: []Location{{File: file, Line: 5, Column: 1}},
		},
	}, results.Entries)
}

func TestIgnoreLine(t *testing.T) {
	tests := []struct {
		name string
		text string
		rest string
		ok   bool
	}{
		{"an ignore line", "# lint:ignore rule-id the reason", " rule-id the reason", true},
		{"spaces after the hash", "#   lint:ignore rule-id the reason", " rule-id the reason", true},
		{"no rule and no reason", "# lint:ignore", "", true},
		{"another comment", "# a comment about lint:ignore", "", false},
		{"a word that starts like the prefix", "# lint:ignored rule-id", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rest, ok := ignoreLine(tt.text)

			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.rest, rest)
		})
	}
}

// An ignore can name every rule that the linter has.
func TestKnownLintRuleIDs(t *testing.T) {
	known := knownLintRuleIDs()

	assert.Contains(t, known, RequireMissingProviderRuleID)
	assert.Contains(t, known, QueryPackMissingRequireRuleID)
	assert.Contains(t, known, PolicyMissingStrictRuleID)
	assert.Contains(t, known, BundleMigrationsValidateGroupConditions)
	assert.Contains(t, known, BundleUnknownFieldRuleID)
	assert.Contains(t, known, PropertyPromptHelpRuleID)
	assert.NotContains(t, known, "no-such-rule")
}

// cnspec policy fmt keeps the comments, so an ignore stays after a format.
func TestLintIgnore_FormatKeepsTheComments(t *testing.T) {
	data, err := os.ReadFile("./testdata/lint-ignore.mql.yaml")
	require.NoError(t, err)
	b, err := ParseYaml(data)
	require.NoError(t, err)

	formatted, err := FormatBundle(b, false)
	require.NoError(t, err)

	assert.Contains(t, string(formatted), "  # lint:ignore require-missing-provider the os provider comes with the connection of each host\n  - uid: ignores-missing\n")
	assert.Contains(t, string(formatted), "      - provider: network # lint:ignore require-unused-provider a later version of the policy reads it\n")
	assert.Contains(t, string(formatted), "      # lint:ignore require-unused-provider a later version of the policy reads it\n      - provider: terraform\n")
}
