// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package privatedir

import "os"

// Owned is always true on Windows, where a FileInfo does not carry the owner
// and access follows the ACL that the parent directory passes on.
func Owned(os.FileInfo) bool { return true }

// Private is always true on Windows, for the same reason.
func Private(os.FileInfo) bool { return true }

func restrict(string) error { return nil }
