// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// controlCharsBundle has the YAML escapes of terminal control characters in
// every text the commands print.
const controlCharsBundle = `policies:
  - uid: demo-policy
    name: "Demo\e[2J policy\nextra"
    version: "1.0.0\r"
    license: "BUSL\e[1A"
    summary: "Sum\e[2Kmary"
    authors:
      - name: "Ann\u009b2J"
        email: "ann@example.com\a"
      - name: "Bob\e[2J"
        email: bob@example.com
    docs:
      desc: "First\e]0;x\a line\nsecond line"
    groups:
      - uid: "demo-group\e[2J"
        type: chapter
        title: "Section\e[2J one"
        checks:
          - uid: demo-check
queries:
  - uid: demo-check
    title: "Check\e[2J\ntitle"
    mql: "1 == 1"
    docs:
      remediation:
        - id: bash
          desc: "Run\e[8m this:\n\n~~~bash\necho one\e[2K\n~~~\n"
frameworks:
  - uid: "demo-framework\e[2J"
    name: "Demo\e[2J framework"
    version: "2.0\r"
`

func writeControlCharsBundle(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "demo.mql.yaml")
	require.NoError(t, os.WriteFile(path, []byte(controlCharsBundle), 0o600))
	previousFile := viper.GetString("file")
	viper.Set("file", path)
	t.Cleanup(func() { viper.Set("file", previousFile) })
	return path
}

func assertPlainText(t *testing.T, output string) {
	t.Helper()
	for _, bad := range []string{"\x1b[2J", "\x1b[2K", "\x1b[1A", "\x1b[8m", "\x1b]", "\a", "\r", "\u009b"} {
		assert.NotContains(t, output, bad)
	}
}

func TestPolicyListPrintsPlainText(t *testing.T) {
	writeControlCharsBundle(t)
	output := captureStdout(t, func() { require.NoError(t, policyListCmd.RunE(policyListCmd, nil)) })
	assertPlainText(t, output)
	assert.Contains(t, output, "Demo[2J policy extra 1.0.0\n")
}

func TestPolicyInfoPrintsPlainText(t *testing.T) {
	writeControlCharsBundle(t)
	output := captureStdout(t, func() { require.NoError(t, policyInfoCmd.RunE(policyInfoCmd, nil)) })
	assertPlainText(t, output)
	for _, want := range []string{
		"Name:        Demo[2J policy extra\n",
		"Version:     1.0.0\n",
		"License:     BUSL[1A\n",
		"Authors:     Ann2J <ann@example.com>\n",
		"          Bob[2J <bob@example.com>\n",
		"Summary:     Sum[2Kmary\n",
		"First]0;x line\nsecond line\n",
		"  1. Section[2J one\n",
	} {
		assert.Contains(t, output, want)
	}
}
