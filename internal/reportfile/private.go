// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reportfile

import (
	"os"
	"syscall"

	"github.com/cockroachdb/errors"
)

// CreatePrivate opens path for writing like Create, and makes sure that only
// the current user can read what is written: the mode Create passes applies to a
// new file only, and says nothing about one that was already there.
//
//   - An existing file of the current user is truncated and set to mode 0600.
//   - An existing file of another user is removed and a new one takes its place,
//     so the report does not end up in a file somebody else owns. A file that is
//     a mount point, as with a single file mounted into a container, cannot be
//     removed and is written in place.
//   - A symlink is refused on every platform.
//
// Devices and pipes are left to Create.
func CreatePrivate(path string) (*os.File, error) {
	f, err := createNew(path)
	if err == nil || !os.IsExist(err) {
		return f, err
	}

	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 && oNoFollow == 0 {
		// Create cannot tell on this platform, so it would write to the target.
		return nil, errors.Newf("%s is a symlink; write to its target or remove it", path)
	}
	if !info.Mode().IsRegular() {
		return Create(path)
	}
	if !owned(info) {
		return replace(path)
	}

	// Without O_TRUNC, so a file that took the place of the one looked at above
	// is still unchanged when the check refuses it.
	f, err = os.OpenFile(path, os.O_WRONLY|oNoFollow, 0)
	if err != nil {
		return nil, err
	}
	if err := sameFile(f, info); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := restrict(f, info); err != nil {
		// A file system that cannot change the mode of a file can still have one
		// for new files.
		_ = f.Close()
		return replace(path)
	}
	if err := f.Truncate(0); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// createNew creates the file at path and fails if anything is there already,
// a symlink included. The owner is not checked: some network file systems give
// a new file to another account than the one that created it.
func createNew(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

func replace(path string) (*os.File, error) {
	if err := os.Remove(path); err != nil {
		if errors.Is(err, syscall.EBUSY) {
			return Create(path)
		}
		return nil, errors.Wrap(err, "cannot replace the existing report file")
	}
	return createNew(path)
}

// sameFile returns an error unless f is the file info describes.
func sameFile(f *os.File, info os.FileInfo) error {
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(opened, info) {
		return errors.Newf("%s was replaced while it was opened", f.Name())
	}
	return nil
}
