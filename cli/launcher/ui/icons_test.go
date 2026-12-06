// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/forms"
)

func TestBitmapsAreSquare(t *testing.T) {
	all := []bitmap{
		bmServer, bmLaptop, bmTerminal, bmCube, bmWhale, bmWheel, bmCloud, bmCloud4,
		bmCode, bmBlocks, bmKey, bmWindow, bmShield, bmDatabase, bmSparkle, bmBranch, bmGrid,
	}
	for i, bm := range all {
		for _, row := range bm {
			require.Len(t, row, iconSize, "bitmap %d", i)
			for _, c := range row {
				assert.Contains(t, ".abcd", string(c), "bitmap %d", i)
			}
		}
	}
}

func TestConnectorIconsKnown(t *testing.T) {
	names := map[string]bool{}
	for _, c := range forms.Catalog(forms.Embedded()) {
		names[c.Name] = true
	}
	for n := range connectorIcons {
		assert.True(t, names[n], "%s is not a connector", n)
	}
}

func TestCardIcon(t *testing.T) {
	withProfile(t, termenv.TrueColor)
	for _, c := range forms.Catalog(forms.Embedded()) {
		lines := cardIcon(entry{Connector: c})
		require.Len(t, lines, 3, c.Name)
		for _, l := range lines {
			assert.Equal(t, iconSize, ansi.StringWidth(l), c.Name)
		}
	}
	// a mixed pixel pair is one ▀ with both colors
	s := renderBitmap(bitmap{"a.....", "ab....", "......", "......", "......", "......"},
		palette{'a': lipgloss.Color("#FF0000"), 'b': lipgloss.Color("#00FF00")})
	assert.Contains(t, s, "▀")
	assert.Equal(t, "      ", strings.Split(s, "\n")[2])
}

func TestCardIconASCII(t *testing.T) {
	withProfile(t, termenv.Ascii)
	lines := cardIcon(entry{Connector: forms.Connector{Name: "local"}, title: "Local system"})
	assert.Equal(t, " LS ", lines[0])
}

func TestMix(t *testing.T) {
	assert.Equal(t, "#808080", mix("#000000", "#FFFFFF", 0.5))
	assert.Equal(t, "bad", mix("bad", "#FFFFFF", 0.5))
}

// An icon's cells of the same colors share one escape sequence.
func TestIconRuns(t *testing.T) {
	withProfile(t, termenv.TrueColor)
	p := palette{'a': lipgloss.Color("#ff0000"), 'b': lipgloss.Color("#00ff00")}
	s := renderBitmap(bitmap{"aaaaaa", "aaaaaa", "......", "......", "aaa...", "......"}, p)
	lines := strings.Split(s, "\n")
	assert.Equal(t, "▀▀▀▀▀▀", ansi.Strip(lines[0]))
	assert.Equal(t, 1, strings.Count(lines[0], "\x1b[0m"), "one run")
	assert.Equal(t, "      ", lines[1])
	assert.Equal(t, "▀▀▀   ", ansi.Strip(lines[2]))
	assert.Equal(t, 1, strings.Count(lines[2], "\x1b[0m"))
}
