// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build !linux && !windows && !darwin

package procstats

import "time"

const fullScanIsCheap = false

func readAll() (Snapshot, error) {
	return Snapshot{At: time.Now()}, ErrUnsupported
}

func readPids([]int) (Snapshot, error) {
	return Snapshot{At: time.Now()}, ErrUnsupported
}
