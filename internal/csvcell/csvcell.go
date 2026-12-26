// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package csvcell prepares cells for CSV files that people open in a spreadsheet
// application.
package csvcell

import (
	"regexp"
	"strconv"
)

// formulaAfterDelimiter matches the start of a formula where an application
// that splits at semicolons or tabs, as Excel does in many locales, begins a new
// cell. A line break can begin one too, because such an application does not see
// the quotes around a cell that is not the first of its line.
var formulaAfterDelimiter = regexp.MustCompile(`([;\t\r\n])([ \x{00A0}]*[=+\-@])`)

// EscapeRow escapes every cell of row in place and returns it. Cells hold names
// and messages from the scanned target. A value such as "=SUM(A1)" is text
// there, so the spreadsheet must not evaluate it.
func EscapeRow(row []string) []string {
	for i := range row {
		row[i] = Escape(row[i])
	}
	return row
}

// Escape puts an apostrophe before anything in value that a spreadsheet
// application would read as the start of a formula. Numbers stay as they are.
func Escape(value string) string {
	if value == "" {
		return value
	}
	if _, err := strconv.ParseFloat(value, 64); err == nil {
		return value
	}
	first, rest := value[:1], value[1:]
	switch first[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + first + formulaAfterDelimiter.ReplaceAllString(rest, "$1'$2")
	}
	return formulaAfterDelimiter.ReplaceAllString(value, "$1'$2")
}
