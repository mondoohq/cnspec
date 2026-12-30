// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package mqlshell

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Below the limit it writes what json.Marshal writes.
func TestEncodeCappedLikeMarshal(t *testing.T) {
	for _, v := range []any{
		nil, "a<b>&\"c\"\n", 1.5, int64(7), true,
		[]any{}, []any(nil), map[string]any{}, map[string]any(nil),
		[]any{map[string]any{"b": 1, "a": []any{"x", nil}, "c": map[string]any{"z": "<"}}},
		map[string]any{"packages": []any{map[string]any{"name": "openssl", "version": "3.0"}}},
	} {
		want, err := json.Marshal(v)
		require.NoError(t, err)
		got, more, err := encodeCapped(v, 1<<20)
		require.NoError(t, err)
		assert.False(t, more)
		assert.Equal(t, string(want), string(got))
	}
}

// Past the limit it stops: a million rows are not encoded whole.
func TestEncodeCappedStops(t *testing.T) {
	rows := make([]any, 1_000_000)
	for i := range rows {
		rows[i] = map[string]any{"name": fmt.Sprintf("pkg%07d", i)}
	}
	got, more, err := encodeCapped(rows, 16<<10)
	require.NoError(t, err)
	assert.True(t, more)
	assert.Less(t, len(got), 17<<10)
	full, _ := json.Marshal(rows)
	assert.Equal(t, string(full[:len(got)]), string(got), "the same bytes, as far as they go")
}

func BenchmarkEncodeMillionRows(b *testing.B) {
	rows := make([]any, 1_000_000)
	for i := range rows {
		rows[i] = map[string]any{"name": fmt.Sprintf("pkg%07d", i)}
	}
	b.Run("Marshal", func(b *testing.B) {
		for range b.N {
			_, _ = json.Marshal(rows)
		}
	})
	b.Run("capped", func(b *testing.B) {
		for range b.N {
			_, _, _ = encodeCapped(rows, DefaultMaxBytes+scrubSlack)
		}
	})
}
