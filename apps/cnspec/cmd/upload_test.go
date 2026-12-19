// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPlatformOnlyFormats(t *testing.T) {
	// A format both sides convert is converted locally, so it is listed once,
	// under cnspec.
	got := platformOnlyFormats([]string{"sarif", "zap"}, []string{"nessus", "sarif", "zap", "gitleaks"})
	assert.Equal(t, []string{"nessus", "gitleaks"}, got)
	assert.Empty(t, platformOnlyFormats([]string{"sarif"}, nil))
}
