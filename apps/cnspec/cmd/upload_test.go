// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql/sbom"
)

func TestSbomAssetNote(t *testing.T) {
	assert.Equal(t, "Asset named by the SBOM: web[2J (ids: //id/1, //id/2, i-123)", sbomAssetNote(&sbom.Sbom{Asset: &sbom.Asset{
		Name:        "web\x1b[2J",
		PlatformIds: []string{"//id/1", "//id/2"},
		ExternalIds: []*sbom.ExternalID{{Id: "i-123"}},
	}}))
	assert.Equal(t, "Asset named by the SBOM: <unnamed asset> (ids: none)", sbomAssetNote(&sbom.Sbom{}))
}

func TestUploadDryRunNamesTheAsset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sbom.json")
	require.NoError(t, os.WriteFile(path, []byte(`{
  "bomFormat": "CycloneDX", "specVersion": "1.5", "version": 1,
  "metadata": {"component": {"type": "container", "name": "web", "bom-ref": "//id/1"}}
}`), 0o600))
	for flag, value := range map[string]string{"format": "cyclonedx", "dry-run": "true"} {
		f := uploadCmd.Flags().Lookup(flag)
		previous := f.Value.String()
		require.NoError(t, f.Value.Set(value))
		t.Cleanup(func() { _ = f.Value.Set(previous) })
	}

	output := captureStdout(t, func() { require.NoError(t, runUpload(uploadCmd, []string{path})) })
	assert.Contains(t, output, "Asset named by the SBOM: web (ids: ")
}
