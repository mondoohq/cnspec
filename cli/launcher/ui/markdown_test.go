// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
)

// md renders src without colour, so tests read the text and layout.
func md(src string, width int) []string {
	out := ansi.Strip(renderMarkdown(src, width))
	lines := strings.Split(out, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return lines
}

func TestMarkdownInline(t *testing.T) {
	got := md("Run `cnspec scan` with **care**, *really*, see [docs](https://example.com) and \\*stars\\*.", 200)
	assert.Equal(t, []string{"Run cnspec scan with care, really, see docs (https://example.com) and *stars*."}, got)

	// A link whose text is its URL is not repeated; underscores in words stay.
	assert.Equal(t, []string{"https://x.io my_var __init"}, md("[https://x.io](https://x.io) my_var __init", 80))
	// A stray marker is text.
	assert.Equal(t, []string{"a * b and `open"}, md("a * b and `open", 80))
}

func TestMarkdownBlocks(t *testing.T) {
	src := strings.Join([]string{
		"# Overview",
		"",
		"**Why this matters**",
		"",
		"First line",
		"continues here.",
		"",
		"1. Open a terminal.",
		"2. Inspect:",
		"",
		"   ```bash",
		"   cat ~/.config/app.json",
		"   ```",
		"",
		"- one",
		"- two",
		"",
		"> quoted",
	}, "\n")
	assert.Equal(t, []string{
		"Overview",
		"",
		"Why this matters",
		"",
		"First line continues here.",
		"",
		"1. Open a terminal.",
		"2. Inspect:",
		"",
		"    cat ~/.config/app.json",
		"",
		"• one",
		"• two",
		"",
		"│ quoted",
	}, md(src, 60))
}

func TestMarkdownCodeBlock(t *testing.T) {
	src := "```\nif x {\n\treturn\n}\n```"
	got := md(src, 30)
	assert.Equal(t, []string{" if x {", "     return", " }"}, got, "no fence lines, indentation kept")
	for _, l := range strings.Split(renderMarkdown(src, 30), "\n") {
		assert.Equal(t, 30, lipgloss.Width(l), "the block is shaded across the width")
	}

	// Long code lines wrap instead of being cut.
	got = md("```\n"+strings.Repeat("x", 25)+"\n```", 12)
	assert.Equal(t, []string{" xxxxxxxxxx", " xxxxxxxxxx", " xxxxx"}, got)
}

func TestMarkdownWrap(t *testing.T) {
	got := md("The quick brown fox jumps over the lazy dog and keeps running far away.", 20)
	for _, l := range got {
		assert.LessOrEqual(t, lipgloss.Width(l), 20, l)
	}
	assert.Equal(t, "The quick brown fox jumps over the lazy dog and keeps running far away.",
		strings.Join(got, " "))

	// List items hang their continuation lines under the text.
	got = md("- alpha beta gamma delta epsilon", 14)
	assert.Equal(t, []string{"• alpha beta", "  gamma delta", "  epsilon"}, got)

	// A word longer than the line is split, and punctuation stays with the
	// code span it follows.
	got = md("see `"+strings.Repeat("a", 16)+"`.", 12)
	assert.Equal(t, []string{"see", strings.Repeat("a", 12), "aaaa."}, got)
}
