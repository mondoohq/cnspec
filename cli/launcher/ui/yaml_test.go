// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestYAMLLines(t *testing.T) {
	src := `# ours
policies:
  - uid: a-b
    version: "1.0"
    tags:
      mondoo.com/requirements: A-1, é
    groups:
      - filters: asset.platform == "debian" # x
        checks:
          - impact: 90
            mql: |
              users.where(uid == 0)

                .all(name == "root")
            docs:
              desc: |
                Not MQL: "quoted" 5
              url: https://example.com/#a
`
	lines := yamlLines(src)
	at := func(word string) *lipgloss.Style {
		t.Helper()
		for _, l := range lines {
			if i := strings.Index(string(l.text), word); i >= 0 {
				return l.styles[len([]rune(string(l.text)[:i]))]
			}
		}
		t.Fatalf("no %q", word)
		return nil
	}
	for word, want := range map[string]*lipgloss.Style{
		"# ours": &hlComment, "policies": &hlResource, "- uid": &hlBracket, "uid: a-b": &hlResource, "a-b": nil,
		`"1.0"`: &hlString, "mondoo.com/req": &hlResource, "A-1": nil, `"debian"`: &hlString, "90": &hlNumber,
		"users.where": &hlResource, "where": &hlKeyword, "== 0": &hlOperator, `"root"`: &hlString,
		"docs": &hlResource, `"quoted"`: nil, "https": nil, "#a": nil,
	} {
		assert.Same(t, want, at(word), word)
	}

	// each line of a real policy is there in full, whatever the width
	data, err := os.ReadFile("../../../content/mondoo-linux-security.mql.yaml")
	require.NoError(t, err)
	want := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	lines = yamlLines(string(data))
	require.Len(t, lines, len(want))
	for i, l := range lines {
		for _, w := range []int{30, 90} {
			got := ""
			for _, row := range l.wrap(w) {
				assert.LessOrEqual(t, ansi.StringWidth(row), w)
				got += strings.TrimSpace(ansi.Strip(row))
			}
			assert.Equal(t, strings.ReplaceAll(want[i], " ", ""), strings.ReplaceAll(got, " ", ""))
		}
	}
}
