// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
)

func TestSpliceCells(t *testing.T) {
	red := "\x1b[31m"
	base := red + "abcdefghij" + "\x1b[0m"
	out := spliceCells(base, "XY", 3, 10)
	assert.Equal(t, "abcXYfghij", ansi.Strip(out))
	assert.Equal(t, 10, ansi.StringWidth(out))
	assert.Contains(t, out, red+"abc", "the cells left of it keep their style")
	assert.Contains(t, ansi.Strip(spliceCells("ab", "XY", 4, 10)), "ab  XY", "a short line is padded")
	assert.Equal(t, "abcXYZ", ansi.Strip(spliceCells("abcdef", "XYZW", 3, 6)), "cut at the width")
	assert.Equal(t, 6, ansi.StringWidth(spliceCells("a界界b", "X", 2, 6)), "a wide rune cut in half")
}
