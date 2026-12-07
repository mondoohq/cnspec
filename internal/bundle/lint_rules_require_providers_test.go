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

	// The findings are in the order of the MRNs of the policies and query
	// packs.
	assert.Equal(t, []*Entry{
		{
			RuleID:   RequireMissingProviderRuleID,
			Level:    LevelError,
			Message:  "query pack 'pack-reads-os-without-require' reads resources of the provider os, which is not in its `require` list, for example in: users",
			Location: []Location{{File: file, Line: 39, Column: 3}},
		},
		{
			RuleID:   RequireUnusedProviderRuleID,
			Level:    LevelWarning,
			Message:  "query pack 'pack-reads-os-without-require' requires the provider network and reads none of its resources",
			Location: []Location{{File: file, Line: 43, Column: 5}},
		},
		{
			RuleID:   RequireMissingProviderRuleID,
			Level:    LevelError,
			Message:  "policy 'reads-os-without-require' reads resources of the provider os, which is not in its `require` list, for example in: service(\"sshd\").installed",
			Location: []Location{{File: file, Line: 2, Column: 3}},
		},
		{
			RuleID:   RequireUnusedProviderRuleID,
			Level:    LevelWarning,
			Message:  "policy 'requires-network-without-use' requires the provider network and reads none of its resources",
			Location: []Location{{File: file, Line: 28, Column: 5}},
		},
	}, results.Entries)
}

func TestShortMql(t *testing.T) {
	t.Run("MQL on several lines is put on one line", func(t *testing.T) {
		assert.Equal(t, `users.where( name == "root" ) != empty`, shortMql("users.where(\n  name == \"root\"\n) != empty\n"))
	})

	t.Run("MQL of more than 120 characters is cut", func(t *testing.T) {
		long := `users.where(name == "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")`

		assert.Equal(t, `users.where(name == "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa...`, shortMql(long))
	})
}
