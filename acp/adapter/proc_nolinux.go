// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build !linux && !windows

package adapter

import "syscall"

// parentDeath does nothing: only Linux can signal a child when its parent
// dies.
func parentDeath(*syscall.SysProcAttr) {}
