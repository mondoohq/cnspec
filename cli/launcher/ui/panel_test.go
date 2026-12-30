// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// On a short screen a panel keeps its buttons: the lines above them give
// way, and so do the taps on those lines; the taps that stay land on the
// lines they belong to.
func TestPanelKeepsButtons(t *testing.T) {
	p := newPanel(40)
	for i := range 10 {
		p.tap(0, p.inner, fmt.Sprintf("row:%d", i))
		p.add(fmt.Sprintf("row %d", i))
	}
	p.buttons(0, true, []struct{ label, act string }{{"OK", "ok"}})
	head := []string{"head"}
	lines, hits := p.draw(head, 40, 8, "T", true, false, false, nil, 1) // room for 5 lines
	require.Len(t, lines, 8)
	acts := map[string]int{}
	for _, h := range hits {
		acts[h.act] = h.y
		assert.Contains(t, ansi.Strip(lines[h.y]), map[bool]string{true: "OK", false: "row"}[h.act == "ok"])
	}
	assert.Contains(t, acts, "ok")
	assert.Equal(t, []string{"row 0", "row 1", "row 2", "row 3"}, func() (out []string) {
		for _, l := range lines[2:6] {
			out = append(out, strings.Trim(ansi.Strip(l), "│ "))
		}
		return out
	}())
	assert.NotContains(t, acts, "row:4") // dropped with its line
	assert.Len(t, hits, 5)
}
