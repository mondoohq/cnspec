// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package procstats

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNextTableSize(t *testing.T) {
	// The kernel asks for more than we have: that, plus slack.
	size, err := nextTableSize(600_000, 512*1024)
	require.NoError(t, err)
	assert.Equal(t, 600_000+processTableSlack, size)

	// It asks for no more than we had, so the table grew after it measured.
	size, err = nextTableSize(400_000, 512*1024)
	require.NoError(t, err)
	assert.Equal(t, 1024*1024, size)

	// Doubling stops at the cap.
	size, err = nextTableSize(40<<20, 48<<20)
	require.NoError(t, err)
	assert.Equal(t, maxProcessTable, size)

	// Past the cap it gives up instead of allocating. The largest uint32 is
	// what would turn negative as an int on 32-bit Windows.
	for _, needed := range []uint32{maxProcessTable + 1, math.MaxUint32} {
		_, err = nextTableSize(needed, 512*1024)
		assert.ErrorIs(t, err, errProcessTableTooLarge, "needed=%d", needed)
	}
	_, err = nextTableSize(1024, maxProcessTable)
	assert.ErrorIs(t, err, errProcessTableTooLarge, "a full-size buffer that is still too small")
}
