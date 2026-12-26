// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/internal/bundle"
)

func TestPolicyGraphPrintsPlainText(t *testing.T) {
	path := writeControlCharsBundle(t)
	tests := []struct {
		name string
		cmd  *cobra.Command
		args []string
		want string
	}{
		{"callers", policyGraphCallersCmd, []string{"demo-check", path}, "group:demo-group[2J"},
		{"callees", policyGraphCalleesCmd, []string{"demo-policy", path}, "group:demo-group[2J"},
		{"reachable", policyGraphReachableCmd, []string{"demo-policy", path}, "group:demo-group[2J"},
		{"paths", policyGraphPathsCmd, []string{"demo-policy", "demo-check", path}, "group:demo-group[2J"},
		{"search", policyGraphSearchCmd, []string{"demo-check", path}, "Check[2J title"},
		{"context", policyGraphContextCmd, []string{"demo-check", path}, "**Title**: Check[2J title\n"},
		{"remediation", policyGraphRemediationCmd, []string{"demo-check", path}, `Run\x1b[8m this:`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output := captureStdout(t, func() { tt.cmd.Run(tt.cmd, tt.args) })
			assertPlainText(t, output)
			assert.Contains(t, output, tt.want)
		})
	}
}

func TestWriteRemediationCode(t *testing.T) {
	results := []bundle.NodeRemediations{{
		QualName:     "check:a",
		Remediations: []bundle.RemediationEntry{{Code: []bundle.CodeBlock{{Lang: "bash", Code: "echo one\x1b[2K\n"}}}},
	}}
	assert.Equal(t, `echo one\x1b[2K`+"\n", captureStdout(t, func() { writeRemediationCode(results, true) }),
		"a terminal shows what the code holds")
	assert.Equal(t, "echo one\x1b[2K\n", captureStdout(t, func() { writeRemediationCode(results, false) }),
		"a pipe gets the code as it is")
}
