// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
)

// `cnspec agent` is experimental: it and the bridge its agents start stay out
// of cnspec --help.
func TestAgentHidden(t *testing.T) {
	help := rootCmd.UsageString()
	for _, name := range []string{"agent", agent.BridgeCommand} {
		c, _, err := rootCmd.Find([]string{name})
		require.NoError(t, err, name)
		require.Equal(t, name, c.Name())
		assert.True(t, c.Hidden, name)
		assert.NotRegexp(t, regexp.MustCompile(`(?m)^\s+`+regexp.QuoteMeta(name)+`\s`), help, name)
	}
	assert.Contains(t, agentCmd.Short, "(experimental)")

	// Its first name still starts it, and stays out of the help too.
	c, _, err := rootCmd.Find([]string{"ui"})
	require.NoError(t, err)
	assert.Same(t, agentCmd, c)
	assert.NotRegexp(t, regexp.MustCompile(`(?m)^\s+ui\s`), help)
}
