// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build linux

package adapter

import "syscall"

// parentDeath has the kernel kill the CLI when the adapter dies. The CLI runs
// in a process group of its own, so a signal to the adapter's group does not
// reach it, and an adapter that is killed outright cannot stop it: without
// this, the CLI would keep running, and spending, with no one reading it.
//
// The signal follows the thread that started the CLI, not the process. Go
// ends an OS thread only when a goroutine locked to it exits, which the
// adapter does not do around a start.
func parentDeath(a *syscall.SysProcAttr) {
	a.Pdeathsig = syscall.SIGKILL
}
