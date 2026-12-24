// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package generator

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/aibom"
)

// All cases in this file are synthetic.

func TestMcpServerToPurl(t *testing.T) {
	digest := "sha256:" + strings.Repeat("ab", 32)
	tests := []struct {
		command string
		args    string
		want    string
	}{
		{"npx", "-y mcp-server", "pkg:npm/mcp-server"},
		{"npx", "--yes @scope/server@1.2.3 postgres://db", "pkg:npm/%40scope/server@1.2.3"},
		{"npx", "-y --registry=https://npm.example.com server", "pkg:npm/server"},
		{"npx", "-y --package=@scope/server run-it", "pkg:npm/%40scope/server"},
		{"npx", "--api-key s3cret server", ""},
		{"npx", "./local/server.js", ""},
		{"uvx", "mcp-server-git --repository /src", "pkg:pypi/mcp-server-git"},
		{"uvx", "--from server[cli]==1.0 run-it", "pkg:pypi/server@1.0"},
		{"uvx", "git+https://example.com/a/b", ""},
		{"pipx", "run server", "pkg:pypi/server"},
		{"docker", "run -i --rm mcp/postgres postgresql://me:s3cret@db/x", "pkg:docker/mcp/postgres"},
		{"docker", "run -i --rm mcp/server s3cret", "pkg:docker/mcp/server"},
		{"docker", "run --rm -ie API_KEY -eA=b --name srv --network=host ghcr.io/org/server:1.2 serve", "pkg:docker/ghcr.io/org/server@1.2"},
		{"docker", "run localhost:5000/server@" + digest, "pkg:docker/localhost%3A5000/server@" + strings.Replace(digest, ":", "%3A", 1)},
		{"docker", "run -i --rm", ""},
		{"docker", "compose up", ""},
		{"node", "server.js", ""},
	}
	for _, tt := range tests {
		t.Run(tt.command+" "+tt.args, func(t *testing.T) {
			assert.Equal(t, tt.want, mcpServerToPurl(CodingAgentMcp{Command: tt.command, Args: strings.Fields(tt.args)}))
		})
	}
}

func TestCleanURL(t *testing.T) {
	for in, want := range map[string]string{
		"":                                     "",
		"https://mcp.example.com/sse":          "https://mcp.example.com/sse",
		"https://me:s3cret@h:8443/a%20b?x=y#z": "https://h:8443/a%20b",
		"https://me:<redacted>@h/a?key=<redacted>": "https://h/a",
		"https://${TOKEN}@h/@scope/x":              "https://h/@scope/x",
		"mongodb://me:s3cret@a:1,b:2/db":           "mongodb://a:1,b:2/db",
		"https://me:s3/cret@h/a":                   "",
		"https://a,https://me:s3cret@b":            "https://a,https://b",
		"${MCP_URL}":                               "${MCP_URL}",
		"localhost:8080/mcp?token=s3cret":          "localhost:8080/mcp",
		"me:s3cret@h/mcp":                          "",
	} {
		assert.Equal(t, want, cleanURL(in), in)
	}
}

func TestCodingAgentURLs_AllFormats(t *testing.T) {
	agent := codingAgentToComponent("cursor", &CodingAgent{
		ConfigPath: "/home/dev/.cursor",
		McpServers: []CodingAgentMcp{
			{Name: "remote", Url: "https://me:s3cret@mcp.example.com/sse?sid=s3cret"},
			{Name: "db", Command: "docker", Args: []string{"run", "-i", "mcp/db", "--dsn=db://me:s3cret@db.example.com/x?p=s3cret", "https://me:s3/cret@h"}},
		},
		ModelEndpoints: []CodingAgentModelEndpoint{{Provider: "custom", URL: "https://me:s3cret@llm.example.com/v1?sid=s3cret"}},
	})
	assert.Equal(t, []string{"run", "-i", "mcp/db", "--dsn=db://db.example.com/x", "(redacted)"}, agent.McpServers[1].Args)
	assert.Equal(t, "https://llm.example.com/v1", agent.ModelEndpoints[0].Url)

	bom := &aibom.AiBom{Generator: &aibom.Generator{}, Asset: &aibom.Asset{Name: "laptop"}, Agents: []*aibom.AgentComponent{agent}}
	for _, format := range []string{aibom.FormatJSON, aibom.FormatMarkdown, aibom.FormatCycloneDxJSON, aibom.FormatCycloneDxXML} {
		var buf bytes.Buffer
		require.NoError(t, aibom.NewFormatter(format).Render(&buf, bom), format)
		assert.Contains(t, buf.String(), "https://mcp.example.com/sse", format)
		assert.NotContains(t, buf.String(), "s3", format)
	}
}
