// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build !linux && !windows

package procstats

func startTreeAccounting() (TreeTracker, error) {
	return nil, ErrUnsupported
}
