// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

var updateScanGolden = flag.Bool("update-scan", false, "rewrite testdata/scanstep.golden")

// A finished scan's step: the summary cnspec writes and the worst failed
// checks, at a wide and a phone width.
func TestScanStepGolden(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	info := summarizeScan(coll, 72*time.Second)
	var b strings.Builder
	fmt.Fprintf(&b, "summary: %s\nfailed: %d\n", info.summary, info.failed)
	for _, w := range []int{100, 45} {
		e := chatEntry{kind: chatScan, text: "Scan This computer", detail: "cnspec scan local", status: "completed", scan: &info}
		lines, hits := scanStep(e, 3, w)
		fmt.Fprintf(&b, "\n%d columns:\n", w)
		for _, l := range lines {
			assert.LessOrEqual(t, ansi.StringWidth(l), w)
			b.WriteString(strings.TrimRight(ansi.Strip(l), " ") + "\n")
		}
		for _, h := range hits {
			assert.Equal(t, "step:3", h.act)
		}
	}
	const path = "testdata/scanstep.golden"
	if *updateScanGolden {
		require.NoError(t, os.WriteFile(path, []byte(b.String()), 0o644))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), b.String())
}
