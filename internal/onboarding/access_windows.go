// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package onboarding

import "os"

// checkDirAccess accepts every directory: a FileInfo on Windows does not carry the
// owner, and access follows the ACL of the parent directory.
func checkDirAccess(string, os.FileInfo) error { return nil }

func ownerOnlyFiles() (restore func()) { return func() {} }
