// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package aibom

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Names and commands come from the target: each stays on its row, without
// escape sequences.
func TestTextListShowsPlainText(t *testing.T) {
	esc := "\x1b]52;c;cHduZWQ=\x07\x1b[2J\u009b2J\n✓ added"
	bom := &AiBom{
		Asset:  &Asset{Name: "asset" + esc},
		Models: []*ModelComponent{{Name: "model" + esc}},
		Agents: []*AgentComponent{{Name: "agent" + esc,
			Skills:     []*AgentSkill{{Name: "skill" + esc}},
			McpServers: []*McpServer{{Name: "mcp" + esc, Command: "run" + esc}},
		}},
	}
	var buf bytes.Buffer
	require.NoError(t, (&TextListFormatter{}).Render(&buf, bom))
	out := buf.String()
	for _, bad := range []string{"\x1b]", "\x1b[2J", "\x07", "\u009b", "\n✓"} {
		assert.NotContains(t, out, bad)
	}
	for _, want := range []string{"asset]52", "model]52", "agent]52", "skill]52", "mcp]52", "run]52"} {
		assert.Contains(t, out, want)
	}
}
