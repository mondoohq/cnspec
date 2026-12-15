// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package adapter

import (
	"os/exec"
	"syscall"
)

// ownGroup starts cmd in a process group of its own, so that kill ends what
// it started too. Where the system can, cmd is also killed when the adapter
// dies (see parentDeath).
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	parentDeath(cmd.SysProcAttr)
}

// kill ends cmd and every process of its group: a grandchild that keeps a
// pipe open cannot hang the exit.
func kill(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = cmd.Process.Kill()
}
