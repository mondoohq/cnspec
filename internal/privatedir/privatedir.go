// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package privatedir prepares directories whose content belongs to one user:
// debug dumps, support bundles and queued jobs.
package privatedir

import (
	"os"
	"path/filepath"

	"github.com/cockroachdb/errors"
)

// Ensure creates path with mode 0700, together with missing parents. A
// directory that already exists is used if Check accepts it, and is changed to
// mode 0700 if other accounts have any access to it.
func Ensure(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	err := os.Mkdir(path, 0o700)
	if err == nil {
		return nil
	}
	if !os.IsExist(err) {
		return err
	}
	if err := Check(path); err != nil {
		return err
	}
	return restrict(path)
}

// Check returns an error unless path is a directory, not a symlink to one, that
// the current user owns.
func Check(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.Newf("%s is not a directory", path)
	}
	if !Owned(info) {
		return errors.Newf("directory %s belongs to another user", path)
	}
	return nil
}
