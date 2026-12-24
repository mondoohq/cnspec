// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package agent

import (
	"os"
	"os/exec"
)

// isMine is true: the directories cnspec asks about are the user's own.
func isMine(os.FileInfo) bool { return true }

func ownGroup(*exec.Cmd) {}

// kill ends cmd; WaitDelay stops waiting for children that outlive it.
func kill(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
