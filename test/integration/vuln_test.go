// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// vulnSbom is the smallest CycloneDX SBOM cnspec vuln accepts: one Debian 12
// package with its PURL.
const vulnSbom = `{"bomFormat":"CycloneDX","specVersion":"1.5","version":1,
 "metadata":{"component":{"type":"operating-system","name":"debian","version":"12"}},
 "components":[{"type":"library","name":"openssl","version":"3.0.11-1~deb12u2",
   "purl":"pkg:deb/debian/openssl@3.0.11-1~deb12u2?distro=debian-12"}]}`

// TestVulnWithoutCredentialsFails pins the exit code of `cnspec vuln` when no
// service account is configured.
//
// The vulnerability analysis runs on the platform. Without credentials nothing
// is analysed, so the command has to fail: an empty report with exit code 0 is
// what a pipeline reads as "no vulnerabilities". The suite's environment points
// MONDOO_CONFIG_PATH at a file that does not exist, which is exactly that case.
func TestVulnWithoutCredentialsFails(t *testing.T) {
	bom := filepath.Join(t.TempDir(), "bom.json")
	require.NoError(t, os.WriteFile(bom, []byte(vulnSbom), 0o600))

	res := run(t, defaultScenarioTimeout, "vuln", "sbom", bom, "--auto-update=false", "-o", "json")
	requireNoProviderPanic(t, res)

	assert.NotEqual(t, 0, res.exitCode,
		"cnspec vuln without credentials analysed nothing and must not exit 0\n%s", res.dump())
	assert.Empty(t, res.stdout,
		"no report may be printed when nothing was analysed\n%s", res.dump())
	assert.Contains(t, string(res.stderr), "cnspec login",
		"the error must say how to provide credentials\n%s", res.dump())
}
