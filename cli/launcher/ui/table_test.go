// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// shells is a reply as agents write it, with inline code in the cells.
const shells = "These users have a login shell:\n\n" +
	"| User | UID | Shell | Notes |\n" +
	"|---|--:|---|---|\n" +
	"| `root` | 0 | `/bin/sh` | Normal; root login is off unless someone turns it on |\n" +
	"| `alice` | 501 | `/bin/zsh` | **Your** account |\n" +
	"| `_setup` | 248 | `/bin/bash` | Used by the setup assistant |\n\n" +
	"Nothing unusual."

func TestTableColumns(t *testing.T) {
	got := md(shells, 120)
	assert.Equal(t, []string{
		"These users have a login shell:",
		"",
		"User    UID  Shell      Notes",
		"──────  ───  ─────────  ────────────────────────────────────────────────────",
		"root      0  /bin/sh    Normal; root login is off unless someone turns it on",
		"alice   501  /bin/zsh   Your account",
		"_setup  248  /bin/bash  Used by the setup assistant",
		"",
		"Nothing unusual.",
	}, got)
	for _, l := range got {
		assert.NotContains(t, l, "|")
		assert.NotContains(t, l, "`")
		assert.NotContains(t, l, "**")
	}
}

func TestTableWrapsCells(t *testing.T) {
	got := md(shells, 60)
	for _, l := range got {
		assert.LessOrEqual(t, ansi.StringWidth(l), 60, l)
	}
	assert.Equal(t, "User    UID  Shell      Notes", got[2])
	assert.Equal(t, "root      0  /bin/sh    Normal; root login is off unless", got[4])
	assert.Equal(t, "                        someone turns it on", got[5])
}

// TestTableRecords: on a phone the columns do not fit, so each row is a
// record of "header: value" lines.
func TestTableRecords(t *testing.T) {
	got := md(shells, 47)
	require.Contains(t, got, "User: root")
	start := 0
	for i, l := range got {
		if l == "User: root" {
			start = i
		}
	}
	assert.Equal(t, []string{
		"User: root",
		"UID: 0",
		"Shell: /bin/sh",
		"Notes: Normal; root login is off unless",
		"  someone turns it on",
		"",
		"User: alice",
	}, got[start:start+7])
	for _, l := range got {
		assert.LessOrEqual(t, ansi.StringWidth(l), 47, l)
	}

	// a two-column table still fits as columns
	assert.Equal(t, []string{"Key  Value", "───  ─────", "a    1"}, md("| Key | Value |\n|---|---|\n| a | 1 |", 47))
}

// TestTableInlineStyles: code and emphasis in cells keep their styles.
func TestTableInlineStyles(t *testing.T) {
	withProfile(t, termenv.TrueColor)
	out := renderMarkdown(shells, 120)
	row := strings.Split(out, "\n")[5] // alice
	assert.Contains(t, row, mdRender("alice", mdCodeSpan))
	assert.Contains(t, row, mdRender("Your", mdBold))
	header := strings.Split(out, "\n")[2]
	assert.Contains(t, header, mdRender("User", mdBold))
}

func TestTableCells(t *testing.T) {
	assert.Equal(t, []string{"a", "b|c", "`x | y`"}, tableCells(`| a | b\|c | `+"`x | y`"+` |`))
	// no header rule: every line is a row
	assert.Equal(t, []string{"a  b", "c  d"}, md("| a | b |\n| c | d |", 40))
	// ragged rows are padded
	assert.Equal(t, []string{"a  b", "─  ─", "c"}, md("| a | b |\n|---|---|\n| c |", 40))
}

// One very wide row does not make every short row as wide: such a table shows
// as its source lines.
func TestTableLimits(t *testing.T) {
	wide := "|" + strings.Repeat("a|", 5_000)
	lines := append([]string{wide}, slices.Repeat([]string{"|b|"}, 2_000)...)
	out := table(lines, 80, "  ")
	assert.Equal(t, "  |b|", out[len(out)-1])
	assert.Equal(t, wide, strings.ReplaceAll(strings.Join(out[:len(out)-2_000], ""), "  ", ""), "all of it")

	lines = append([]string{"|" + strings.Repeat("a|", 100)}, slices.Repeat([]string{"|b|"}, 10_000)...)
	out = table(lines, 80, "")
	assert.Equal(t, "|b|", out[len(out)-1], "mostly filled in")

	long := slices.Repeat([]string{"|a|b|c|d|e|f|"}, 10_000)
	assert.Equal(t, "a  b  c  d  e  f", ansi.Strip(table(long, 80, "")[0]), "a long table stays one")
}

// A word too long for its column breaks where a reader sees a boundary: a
// dotted field name after the dot, a camel-case name before the capital.
func TestTableBreaksFieldNamesAtBoundaries(t *testing.T) {
	assert.Equal(t, "subject.", softCut("subject.commo"))
	assert.Equal(t, "publicKey", softCut("publicKeyCurv"))
	assert.Equal(t, "83:03:fd:", softCut("83:03:fd:e"))
	assert.Equal(t, "abcdefghijklm", softCut("abcdefghijklm"), "no boundary: the cut stays")
	assert.Equal(t, "a.bcdefghijkl", softCut("a.bcdefghijkl"), "a boundary only in the first half would leave the line mostly empty")
	assert.Equal(t, "", softCut(""))

	lines := wrapWords(inlineTokens("subject.commonName", 0), 13, "", "")
	assert.Equal(t, []string{"subject.", "commonName"}, lines)
	lines = wrapWords(inlineTokens("publicKeyAlgorithm", 0), 13, "", "")
	assert.Equal(t, []string{"publicKey", "Algorithm"}, lines)

	// in a table: the header cells of a query result
	out := compactTable([]string{
		"| subject.commonName | issuer.commonName | publicKeyAlgorithm | publicKeyCurve |",
		"| --- | --- | --- | --- |",
		"| example.com | Cloudflare TLS Issuing ECC CA 3 | ECDSA | P-256 |",
	}, 60)
	require.GreaterOrEqual(t, len(out), 2)
	assert.Equal(t, []string{"subject.", "issuer.", "publicKey", "publicKeyCurve"}, strings.Fields(ansi.Strip(out[0])))
	assert.Equal(t, []string{"commonName", "commonName", "Algorithm"}, strings.Fields(ansi.Strip(out[1])))
}
