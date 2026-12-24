// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package reportfile opens the files a report format writes to disk.
//
// Every format writes the same kind of content -- cloud account ids and ARNs, the
// MQL source of every check, rendered assessments carrying the observed values,
// and the raw output of data queries -- into a path the user chose, from a scan
// that is routinely running as root. That makes two properties non-negotiable and
// identical across formats, which is why they live here rather than in each one:
//
//   - the file is created 0600, so it is not readable by every local account;
//   - the open does not follow a symlink, so a link pre-placed at an output path
//     cannot redirect the write onto a file outside the output directory and have
//     it truncated and overwritten with the findings.
//
// Report filenames are predictable by design (OCSF uses eight fixed class names,
// OHDF derives the name from the asset), so pre-placing that link needs no race
// and no guesswork -- only write access to the output directory.
package reportfile

import (
	"os"
	"path"
	"path/filepath"
)

// Mode is the mode of the files Create makes.
const Mode os.FileMode = 0o600

// Create opens path for writing, truncating an existing regular file, and fails
// rather than following a symlink. Use it for every file a report format writes.
func Create(path string) (*os.File, error) {
	return CreateWithMode(path, Mode)
}

// CreateWithMode is Create for output that other accounts are meant to read,
// such as lint results a later CI step picks up under a different user. perm
// applies to a new file only and is subject to the umask.
func CreateWithMode(path string, perm os.FileMode) (*os.File, error) {
	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if !isStdStream(path) {
		flags |= oNoFollow
	}
	return os.OpenFile(path, flags, perm)
}

// isStdStream reports whether name is one of the /dev names of the process's
// own open files, such as /dev/stdout or the /dev/fd/63 a shell passes for
// >(command). They are symlinks by design, in a directory only the system
// writes to.
func isStdStream(name string) bool {
	name = path.Clean(filepath.ToSlash(name))
	return name == "/dev/stdout" || name == "/dev/stderr" || path.Dir(name) == "/dev/fd"
}

// WriteFile writes data to path the way Create opens it.
func WriteFile(path string, data []byte) error {
	f, err := Create(path)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Replace removes the file at path, if there is one, and creates a new one that
// only the current user can read. Unlike Create it never writes into a file that
// was already there, so the mode and the owner are always those of a new file.
func Replace(path string) (*os.File, error) {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, Mode)
}
