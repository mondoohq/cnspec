// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package csvcell

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEscape(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "empty", input: "", expected: ""},
		{name: "plain", input: "libblkid1", expected: "libblkid1"},
		{name: "equals formula", input: "=HYPERLINK(\"http://evil\")", expected: "'=HYPERLINK(\"http://evil\")"},
		{name: "plus", input: "+1+1", expected: "'+1+1"},
		{name: "minus", input: "-2+3", expected: "'-2+3"},
		{name: "at", input: "@SUM(A1)", expected: "'@SUM(A1)"},
		{name: "tab", input: "\t=1", expected: "'\t=1"},
		{name: "carriage return", input: "\r=1", expected: "'\r=1"},
		{name: "formula char not leading", input: "a=b", expected: "a=b"},
		{name: "after a semicolon", input: "x;=1+1;", expected: "x;'=1+1;"},
		{name: "after a semicolon and a space", input: "x; @SUM(A1)", expected: "x;' @SUM(A1)"},
		{name: "after a tab", input: "x\t+1+1", expected: "x\t'+1+1"},
		{name: "after a line break", input: "x\n=1\r\n-2+3", expected: "x\n'=1\r\n'-2+3"},
		{name: "at the start and after a semicolon", input: "=1;=2", expected: "'=1;'=2"},
		{name: "after another semicolon", input: ";;=1", expected: ";;'=1"},
		{name: "text after a semicolon", input: "ignored; preview", expected: "ignored; preview"},
		{name: "negative number", input: "-5.2", expected: "-5.2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, Escape(tt.input))
		})
	}
}
