// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package generator

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/aibom"
)

// claudeEndpointsDataPoint is the JSON of the mondoo-aibom-agent-claude-code-model-endpoints
// query result: the agent block with only its modelEndpoints, no configPath.
const claudeEndpointsDataPoint = `{"claude.code": {"modelEndpoints": [
  {"provider": "aws-bedrock", "category": "cloud", "host": "", "url": "", "region": "eu-central-1",
   "geography": "eu", "authMethod": "cloud-credentials", "source": "managed-settings",
   "models": ["eu.anthropic.claude-sonnet-4-5-20250929-v1:0"], "isDefault": true},
  {"provider": "unknown", "category": "unknown", "source": "observed", "models": ["glm-4.6"], "isDefault": false}
]}}`

func TestModelEndpointsDataPoint_Decode(t *testing.T) {
	var fields AiBomFields
	require.NoError(t, json.Unmarshal([]byte(claudeEndpointsDataPoint), &fields))
	require.NotNil(t, fields.ClaudeCode)
	assert.Empty(t, fields.ClaudeCode.ConfigPath, "an endpoints data point must not look like an agent block")
	require.Len(t, fields.ClaudeCode.ModelEndpoints, 2)

	eps := modelEndpointsToAibom(fields.ClaudeCode.ModelEndpoints)
	assert.Equal(t, &aibom.ModelEndpoint{
		Provider:   "aws-bedrock",
		Category:   "cloud",
		Region:     "eu-central-1",
		Geography:  "eu",
		AuthMethod: "cloud-credentials",
		Source:     "managed-settings",
		Models:     []string{"eu.anthropic.claude-sonnet-4-5-20250929-v1:0"},
		IsDefault:  true,
	}, eps[0])
}

func TestAttachModelEndpoints(t *testing.T) {
	claude := codingAgentToComponent("claude.code", &CodingAgent{ConfigPath: "/Users/dev/.claude"})
	bedrock := &aibom.AgentComponent{Name: "claude.code", Provider: "aws-bedrock"}
	bom := &aibom.AiBom{Agents: []*aibom.AgentComponent{bedrock, claude}}

	attachModelEndpoints(bom, map[string][]*aibom.ModelEndpoint{
		"claude.code": {{Provider: "anthropic", Category: "first-party", IsDefault: true}},
		"aider":       {{Provider: "openrouter", Category: "aggregator"}},
	})

	require.Len(t, bom.Agents, 3, "an agent known only by its endpoints gets a component")
	assert.Empty(t, bedrock.ModelEndpoints, "only the local agent component of that name receives them")
	require.Len(t, claude.ModelEndpoints, 1)
	assert.Equal(t, "anthropic", claude.ModelEndpoints[0].Provider)
	assert.Equal(t, "aider", bom.Agents[2].Name)
	assert.Equal(t, "openrouter", bom.Agents[2].ModelEndpoints[0].Provider)
}

func TestModelEndpoints_CycloneDX(t *testing.T) {
	agent := codingAgentToComponent("claude.code", &CodingAgent{
		ConfigPath: "/Users/dev/.claude",
		ModelEndpoints: []CodingAgentModelEndpoint{{
			Provider: "aws-bedrock", Category: "cloud", Region: "eu-central-1", Geography: "eu",
			Source: "managed-settings", Models: []string{"eu.anthropic.claude-sonnet-4-5-20250929-v1:0"}, IsDefault: true,
		}},
	})
	bom := &aibom.AiBom{
		Generator: &aibom.Generator{Vendor: "Mondoo, Inc.", Name: "cnspec", Version: "13.0.0"},
		Asset:     &aibom.Asset{Name: "dev-laptop"},
		Agents:    []*aibom.AgentComponent{agent},
	}

	var buf bytes.Buffer
	require.NoError(t, (&aibom.CycloneDXFormatter{Format: 1}).Render(&buf, bom))
	out := buf.String()
	for _, want := range []string{
		`"mondoo:agent:modelEndpoint:0:provider"`, `"aws-bedrock"`,
		`"mondoo:agent:modelEndpoint:0:region"`, `"eu-central-1"`,
		`"mondoo:agent:modelEndpoint:0:model"`, `"mondoo:agent:modelEndpoint:0:default"`,
	} {
		assert.Contains(t, out, want)
	}
}
