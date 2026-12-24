// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFrameworkListPrintsPlainText(t *testing.T) {
	writeControlCharsBundle(t)
	output := captureStdout(t, func() { require.NoError(t, frameworkListCmd.RunE(frameworkListCmd, nil)) })
	assertPlainText(t, output)
	assert.Contains(t, output, "Demo[2J framework 2.0")
	assert.Contains(t, output, "demo-framework[2J")
}
