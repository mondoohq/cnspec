// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package reportfile

import "os"

// owned is always true on Windows, where a FileInfo does not carry the owner
// and access follows the ACL that the parent directory passes on.
func owned(os.FileInfo) bool { return true }

func restrict(*os.File, os.FileInfo) error { return nil }
