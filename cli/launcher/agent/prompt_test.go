// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
)

var backticked = regexp.MustCompile("`([^`]+)`")

// examples are the MQL in the instructions and the guides: the lines of
// the core prompt's list, and what the guides put in backticks.
func examples(t *testing.T) []string {
	var out []string
	_, list, _ := strings.Cut(coreInstructions, "MQL that works on a host\n")
	list, _, _ = strings.Cut(list, "\n\n")
	for _, l := range strings.Split(list, "\n") {
		l = strings.TrimPrefix(l, "- ")
		l, _, _ = strings.Cut(l, "   (")
		for _, q := range strings.Split(l, ", ") {
			out = append(out, strings.TrimSpace(q))
		}
	}
	for _, topic := range guideTopics() {
		g, err := Guide(topic)
		require.NoError(t, err)
		for _, m := range backticked.FindAllStringSubmatch(g, -1) {
			out = append(out, m[1])
		}
	}
	return out
}

// Every example compiles, where the providers are installed (a developer
// machine; CI may have none).
func TestExamplesCompile(t *testing.T) {
	if !mqlshell.Compiles("asset.name") || !mqlshell.Compiles("macos.firewall.enabled") {
		t.Skip("the os provider is not installed")
	}
	require.False(t, mqlshell.Compiles("nope.x"), "the check checks")
	ex := examples(t)
	require.Greater(t, len(ex), 30)
	for _, q := range ex {
		assert.True(t, mqlshell.Compiles(q), q)
	}
}

func TestGuide(t *testing.T) {
	assert.Equal(t, []string{"checks", "hosts", "mql", "targets"}, guideTopics())
	g, err := Guide(" Targets ")
	require.NoError(t, err)
	assert.Contains(t, g, "https://github.com/mondoohq/secure-stack", "credits the skills it distills")
	_, err = Guide("../prompt")
	assert.ErrorContains(t, err, "there are: checks, hosts, mql, targets")
}
