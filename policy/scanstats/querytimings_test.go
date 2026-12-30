// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scanstats

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQueryTimingsOffByDefault(t *testing.T) {
	StopQueryTimings()
	RecordQuery("a", "x", time.Second)
	assert.Equal(t, int64(0), StopQueryTimings().Count)
}

func TestQueryTimingsKeepTheSlowest(t *testing.T) {
	StartQueryTimings()
	for i := 1; i <= 100; i++ {
		RecordQuery(fmt.Sprintf("q%d", i), "mql", time.Duration(i)*time.Millisecond)
	}
	RecordQuery("long", strings.Repeat("x", 500), time.Second)
	got := StopQueryTimings()
	assert.Equal(t, int64(101), got.Count)
	require.Len(t, got.Slowest, maxSlowQueries)
	assert.Equal(t, "long", got.Slowest[0].CodeID)
	assert.Equal(t, 1.0, got.Slowest[0].DurationS)
	assert.LessOrEqual(t, len(got.Slowest[0].Source), maxQuerySource+len("…"))
	assert.Equal(t, "q100", got.Slowest[1].CodeID)
	assert.Equal(t, "q77", got.Slowest[maxSlowQueries-1].CodeID)
}
