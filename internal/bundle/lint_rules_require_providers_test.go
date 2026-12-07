// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLintRequiredProviders_Pass(t *testing.T) {
	results, err := Lint(schema, testLintOptions, "./testdata/pass-require-providers.mql.yaml")
	require.NoError(t, err)

	assert.Empty(t, results.Entries)
}

func TestLintRequiredProviders_Fail(t *testing.T) {
	file, err := filepath.Abs("./testdata/fail-require-providers.mql.yaml")
	require.NoError(t, err)

	results, err := Lint(schema, testLintOptions, file)
	require.NoError(t, err)

	// One finding for each rule and policy, with all its providers. The
	// findings are in the order of the MRNs of the policies and query packs.
	assert.Equal(t, []*Entry{
		{
			RuleID:   RequireMissingProviderRuleID,
			Level:    LevelError,
			Message:  "query pack 'pack-reads-os-without-require' reads resources of providers that are not in its `require` list: os (in: users)",
			Location: []Location{{File: file, Line: 57, Column: 3}},
		},
		{
			RuleID:   RequireUnusedProviderRuleID,
			Level:    LevelWarning,
			Message:  "query pack 'pack-reads-os-without-require' requires providers whose resources it does not read: network",
			Location: []Location{{File: file, Line: 57, Column: 3}},
		},
		{
			RuleID:   RequireMissingProviderRuleID,
			Level:    LevelError,
			Message:  "policy 'reads-os-without-require' reads resources of providers that are not in its `require` list: os (in: service(\"sshd\").installed)",
			Location: []Location{{File: file, Line: 2, Column: 3}},
		},
		{
			RuleID:   RequireMissingProviderRuleID,
			Level:    LevelError,
			Message:  "policy 'reads-two-providers-without-require' reads resources of providers that are not in its `require` list: network (in: dns(\"mondoo.com\").mx != empty), os (in: service(\"sshd\").installed)",
			Location: []Location{{File: file, Line: 38, Column: 3}},
		},
		{
			RuleID:   RequireUnusedProviderRuleID,
			Level:    LevelWarning,
			Message:  "policy 'requires-network-without-use' requires providers whose resources it does not read: network",
			Location: []Location{{File: file, Line: 20, Column: 3}},
		},
	}, results.Entries)
}

func TestSampleMql(t *testing.T) {
	t.Run("MQL on several lines is put on one line", func(t *testing.T) {
		assert.Equal(t, `users.where( name == "root" ) != empty`, sampleMql("users.where(\n  name == \"root\"\n) != empty\n"))
	})

	t.Run("comment lines are left out", func(t *testing.T) {
		assert.Equal(t, `vulnmgmt.advisories.length == 0`, sampleMql("# Not available, or not loadable\n// on every platform\nvulnmgmt.advisories.length == 0\n"))
	})

	t.Run("long MQL is cut", func(t *testing.T) {
		long := `users.where(name == "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")`

		assert.Equal(t, `users.where(name == "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa...`, sampleMql(long))
	})
}
