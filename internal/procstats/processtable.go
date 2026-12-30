// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package procstats

import (
	"errors"
	"strconv"
)

// The sizing of the buffer the Windows process table is read into. It is
// plain arithmetic, kept out of the Windows-only file so it is tested on every
// platform.

// maxProcessTable bounds the buffer for one process-table read. An entry
// takes about 300 bytes per process plus 80 per thread, so a host with 5,000
// processes and 100,000 threads needs about 10 MiB.
const maxProcessTable = 64 << 20

// processTableSlack is room added to the size the kernel asks for: the table
// grows between the size query and the read when processes start.
const processTableSlack = 64 << 10

var errProcessTableTooLarge = errors.New("the process table is larger than " + strconv.Itoa(maxProcessTable>>20) + " MiB")

// nextTableSize is the buffer size to retry with after the kernel said the
// table needs `needed` bytes and a buffer of `have` bytes was too small. The
// size is checked in uint64 before it becomes an int, so it cannot overflow
// on 32-bit Windows.
func nextTableSize(needed uint32, have int) (int, error) {
	size := uint64(needed) + processTableSlack
	if size <= uint64(have) {
		// The kernel asked for no more than we had: the table grew after
		// it measured it.
		size = uint64(have) * 2
	}
	if size > maxProcessTable {
		if uint64(have) >= maxProcessTable || uint64(needed) > maxProcessTable {
			return 0, errProcessTableTooLarge
		}
		size = maxProcessTable
	}
	return int(size), nil
}
