// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package termtext

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLinef(t *testing.T) {
	args := []any{"web\n" + csiClear, 7}
	assert.Equal(t, "- web [2J (7)\n", Linef("- %s (%d)\n", args...))
	assert.Equal(t, "web\n"+csiClear, args[0], "the arguments of the caller stay as they are")
}
