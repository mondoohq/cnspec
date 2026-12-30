// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// spliceCells draws over on base from cell x, w cells wide at most: the
// cells of base left and right of it keep their text and styles. A wide
// rune that over cuts in half becomes a space.
func spliceCells(base, over string, x, w int) string {
	ow := ansi.StringWidth(over)
	if x >= w || ow == 0 {
		return ansi.Truncate(base, w, "")
	}
	over = ansi.Truncate(over, w-x, "")
	ow = ansi.StringWidth(over)
	left := ansi.Truncate(base, x, "")
	left += strings.Repeat(" ", x-ansi.StringWidth(left))
	right := ""
	if bw := ansi.StringWidth(base); bw > x+ow {
		right = ansi.TruncateLeft(base, x+ow, "")
		// TruncateLeft drops a wide rune it cuts: fill its cell
		right = strings.Repeat(" ", max(bw-x-ow-ansi.StringWidth(right), 0)) + right
	}
	return left + "\x1b[0m" + over + "\x1b[0m" + right
}
