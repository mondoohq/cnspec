// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPiDetect(t *testing.T) {
	bin, home := t.TempDir(), t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", "")
	require.NoError(t, os.WriteFile(filepath.Join(bin, "pi"), []byte("#!/bin/sh\n"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".pi", "agent"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".pi", "agent", "settings.json"),
		[]byte(`{"defaultProvider":"ollama","defaultModel":"qwen3.5:4b"}`), 0o600))
	found := Detect(bin, home)
	i := slices.IndexFunc(found, func(f Found) bool { return f.ID == "pi" })
	require.GreaterOrEqual(t, i, 0)
	assert.Equal(t, "ollama/qwen3.5:4b", found[i].Model)
	assert.Equal(t, adapterPi, found[i].Adapter)
	assert.True(t, found[i].SystemPrompt, "the instructions go in the system prompt")
}
