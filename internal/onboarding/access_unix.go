// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package onboarding

import (
	"fmt"
	"os"
	"syscall"
)

// checkDirAccess returns an error unless the directory info describes belongs to the
// current user and is not writable by everyone.
func checkDirAccess(dirname string, info os.FileInfo) error {
	if st, ok := info.Sys().(*syscall.Stat_t); ok && int64(st.Uid) != int64(os.Geteuid()) {
		return fmt.Errorf("directory %s belongs to another user, choose a directory of your own", dirname)
	}
	if info.Mode().Perm()&0o002 != 0 {
		return fmt.Errorf("directory %s is writable by all users, choose another one or run: chmod o-w %s", dirname, dirname)
	}
	return nil
}

// ownerOnlyFiles makes the files that this process and its children create accessible
// to the current user only, until the returned function is called.
func ownerOnlyFiles() (restore func()) {
	previous := syscall.Umask(0o077)
	return func() { syscall.Umask(previous) }
}
