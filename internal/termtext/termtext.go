// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package termtext prepares text for a terminal.
//
// Text cnspec did not write (names and messages of the scanned target, policy
// bundles, config files, an agent's messages) can carry escape sequences a
// terminal acts on: OSC 52 writes the clipboard, OSC 0 sets the window title,
// CSI 2J clears the screen. Clean and Line drop them from such text before it is
// styled, and Frame is the last guard on everything that is written.
package termtext

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Clean drops C0 and C1 control characters except newline and tab, DEL,
// and invalid UTF-8 (a lone 0x9b byte is CSI to some terminals).
func Clean(s string) string {
	if printable(s) {
		return s
	}
	s = strings.ToValidUTF8(s, "")
	return strings.Map(func(r rune) rune {
		if control(r) {
			return -1
		}
		return r
	}, s)
}

func control(r rune) bool {
	return (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f || (r >= 0x80 && r < 0xa0)
}

// printable tells whether s is printable ASCII, newlines and tabs: nothing to
// clean.
func printable(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 0x7f || (c < 0x20 && c != '\n' && c != '\t') {
			return false
		}
	}
	return true
}

// Line is Clean for text that belongs on one line, such as a name in a list or
// a table cell: line breaks and tabs become spaces.
func Line(s string) string {
	return lineBreaks.Replace(Clean(s))
}

var lineBreaks = strings.NewReplacer("\n", " ", "\t", " ")

// Visible shows control characters as escapes, for text the user must see
// exactly, such as a query they approve.
func Visible(s string) string {
	if printable(s) {
		return s
	}
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(s, "�") {
		if control(r) {
			fmt.Fprintf(&b, `\x%02x`, r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Frame keeps the colours and styles of a frame (SGR, ESC [ … m) and
// drops every other escape sequence and control character: whatever got
// past Clean cannot reach the terminal.
func Frame(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return control(r) && r != 0x1b || r == utf8.RuneError }) && !hasForeignEscape(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			if n := sgrLen(s[i:]); n > 0 {
				b.WriteString(s[i : i+n])
				i += n
				continue
			}
			i++ // the ESC alone: what followed is shown as text
			continue
		}
		if strings.HasPrefix(s[i:], "\r\n") { // a line break on Windows
			b.WriteString("\r\n")
			i += 2
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if (r == utf8.RuneError && size <= 1) || control(r) {
			i += max(size, 1)
			continue
		}
		b.WriteString(s[i : i+size])
		i += size
	}
	return b.String()
}

// hasForeignEscape tells whether s has an ESC that does not start an SGR.
func hasForeignEscape(s string) bool {
	for i := strings.IndexByte(s, 0x1b); i >= 0; {
		n := sgrLen(s[i:])
		if n == 0 {
			return true
		}
		j := strings.IndexByte(s[i+n:], 0x1b)
		if j < 0 {
			return false
		}
		i += n + j
	}
	return false
}

// sgrLen is the length of the SGR sequence s starts with, or 0.
func sgrLen(s string) int {
	if len(s) < 3 || s[0] != 0x1b || s[1] != '[' {
		return 0
	}
	for i := 2; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9', c == ';', c == ':':
		case c == 'm':
			return i + 1
		default:
			return 0
		}
	}
	return 0
}
