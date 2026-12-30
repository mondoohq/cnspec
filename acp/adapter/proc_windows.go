// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package adapter

import "os/exec"

func ownGroup(*exec.Cmd) {}

// kill ends cmd; WaitDelay stops waiting for children that outlive it.
func kill(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
