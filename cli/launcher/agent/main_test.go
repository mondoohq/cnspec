// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"os"
	"strings"
	"testing"
)

// TestMain runs the tests apart from the machine: no variables that point
// at a model server, and no probe of the servers running on it (tests that
// probe one set withPresets to their own). CNSPEC_ACP_RECORD and its
// companions stay: they opt in to recording the installed agents.
func TestMain(m *testing.M) {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if IsAgentEnv(k) && !strings.HasPrefix(k, "CNSPEC_ACP_") {
			os.Unsetenv(k)
		}
	}
	presets := append([]llmPreset{}, llmPresets...)
	for i := range presets {
		presets[i].base = "http://127.0.0.1:1/v1" // nothing listens there
	}
	llmPresets = presets
	os.Exit(m.Run())
}
