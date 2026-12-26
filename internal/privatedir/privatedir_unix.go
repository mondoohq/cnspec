// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package privatedir

import (
	"os"
	"syscall"
)

// Owned reports whether the current user owns the file info describes.
func Owned(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int64(st.Uid) == int64(os.Geteuid())
}

// Private reports whether only the owner can access the file info describes.
func Private(info os.FileInfo) bool { return info.Mode().Perm()&0o077 == 0 }

func restrict(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if Private(info) {
		return nil
	}
	return os.Chmod(path, 0o700)
}
