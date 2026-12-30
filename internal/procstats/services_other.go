// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package procstats

// ServiceProcesses is Windows only.
func ServiceProcesses() (map[int][]string, error) {
	return nil, ErrUnsupported
}
