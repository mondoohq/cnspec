// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"os"
	"os/exec"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Without a recognized `os` provider, nothing replaces the Run these commands
// are declared with. It must not exit 0, which reads as a completed scan.
func TestCommandsFailWithoutDefaultTarget(t *testing.T) {
	const envCommand = "CNSPEC_TEST_RUN_WITHOUT_DEFAULT_TARGET"
	commands := map[string]*cobra.Command{
		"scan":  scanCmd,
		"shell": shellCmd,
		"vuln":  vulnCmd,
		"sbom":  sbomCmd,
		"aibom": aibomCmd,
	}

	// the child process: run the command as cobra would
	if name := os.Getenv(envCommand); name != "" {
		commands[name].Run(commands[name], nil)
		os.Exit(0)
	}

	for name, command := range commands {
		t.Run(name, func(t *testing.T) {
			require.NotNil(t, command.Run, "the command must stay runnable in --help")

			child := exec.Command(os.Args[0], "-test.run=^TestCommandsFailWithoutDefaultTarget$")
			child.Env = append(os.Environ(), envCommand+"="+name)
			out, err := child.CombinedOutput()

			var exitErr *exec.ExitError
			require.ErrorAs(t, err, &exitErr, "expected a non-zero exit, got output: %s", out)
			assert.Equal(t, 1, exitErr.ExitCode())
			assert.Contains(t, string(out), "cannot select the local system")
		})
	}
}
