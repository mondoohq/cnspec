// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package adapter

import (
	"encoding/json"
	"strings"
	"testing"

	acp "github.com/coder/acp-go-sdk"
)

func TestParseAgentDef(t *testing.T) {
	tools := claudeToolNames(GatedTools)
	if d, err := parseAgentDef(nil, tools); d != nil || err != nil {
		t.Errorf("no definition: %v, %v", d, err)
	}
	// An absolute directory on every OS: "/" is not one on Windows.
	root, _ := json.Marshal(t.TempDir())
	for _, tc := range []struct {
		def, field string // field: the field the error names, "" for valid
	}{
		{`{"name":"a","prompt":"p"}`, ""},
		{`{"name":"a","prompt":"p","tools":[]}`, ""},
		{`{"name":"code-reviewer","prompt":"p","tools":["Read","Skill"],"model":"claude-sonnet-5-5","maxTurns":4,"outputSchema":{}}`, ""},
		{`{"name":"","prompt":"p"}`, "name"},
		{`{"name":"-a","prompt":"p"}`, "name"},
		{`{"name":"a/b","prompt":"p"}`, "name"},
		{`{"name":"a","prompt":"  "}`, "prompt"},
		{`{"name":"a","prompt":"p","tools":["read"]}`, "tools"},
		{`{"name":"a","prompt":"p","tools":["Read","Read"]}`, "tools"},
		{`{"name":"a","prompt":"p","model":"a b"}`, "model"},
		{`{"name":"a","prompt":"p","maxTurns":-1}`, "maxTurns"},
		{`{"name":"a","prompt":"p","outputSchema":[1]}`, "outputSchema"},
		{`{"name":"a","prompt":"p","skills":{"dir":"rel","names":["x"]}}`, "skills.dir"},
		{`{"name":"a","prompt":"p","skills":{"dir":` + string(root) + `,"names":[]}}`, "skills.names"},
		{`{"name":"a","prompt":"p","skills":{"dir":` + string(root) + `,"names":["../etc"]}}`, "skills.names"},
		{`{"name":"a","prompt":"p","permissions":["Bash(*)"]}`, "permissions"},
	} {
		t.Run(tc.def, func(t *testing.T) {
			d, err := parseAgentDef(acp.Meta{MetaAgent: json.RawMessage(tc.def)}, tools)
			switch {
			case tc.field == "" && err != nil:
				t.Error(err)
			case tc.field == "" && d == nil:
				t.Error("no definition")
			case tc.field != "" && err == nil:
				t.Errorf("accepted, want an error about %s", tc.field)
			case tc.field != "" && !strings.Contains(err.Error(), tc.field):
				t.Errorf("%v does not name %s", err, tc.field)
			}
		})
	}
	none, _ := parseAgentDef(acp.Meta{MetaAgent: json.RawMessage(`{"name":"a","prompt":"p","tools":[]}`)}, tools)
	if none.Tools == nil || len(*none.Tools) != 0 {
		t.Error("tools [] is not kept apart from no tool list")
	}
	if _, err := parseAgentDef(acp.Meta{MetaAgent: json.RawMessage(`{"name":"a","prompt":"p","tools":["Bash"]}`)}, claudeToolNames(NoTools)); err == nil {
		t.Error("a definition added a built-in tool to a session without them")
	}
	// Meta round-trips through the parser.
	meta, err := AgentDefinition{Name: "a", Prompt: "p"}.Meta()
	if err != nil {
		t.Fatal(err)
	}
	if d, err := parseAgentDef(meta, tools); err != nil || d.Name != "a" || d.Prompt != "p" {
		t.Errorf("Meta: %v, %v", d, err)
	}
}

// A copied SKILL.md keeps the frontmatter that describes the skill; what would
// widen the session goes.
func TestSkillText(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"descriptive fields stay": {"---\nname: a\ndescription: |\n  one\n  two\nargument-hint: \"[file]\"\n---\nBody\n",
			"---\nargument-hint: '[file]'\ndescription: |\n    one\n    two\nname: a\n---\nBody\n"},
		"others go": {"---\nname: a\nallowed-tools: Bash\nmodel: opus\nhooks:\n  PreToolUse:\n    - hooks: [{type: command, command: x}]\n---\nBody",
			"---\nname: a\n---\nBody"},
		"not YAML":                 {"---\r\nname: a\r\ndescription: Use when: asked\r\nallowed-tools: Bash\r\n---\r\nBody", "---\ndescription: 'Use when: asked'\nname: a\n---\nBody"},
		"byte order mark":          {"\ufeff---\nallowed-tools: Bash\n---\nBody", "---\n---\nBody"},
		"an end within a line":     {"---\ndescription: a --- b\n---\nBody", "---\ndescription: a\n---\nb\n---\nBody"},
		"an escaped end":           {"---\ndescription: \"a \\x2d-- b\"\n---\nBody", "---\ndescription: a -- b\n---\nBody"},
		"no frontmatter":           {"Body", "---\n---\nBody"},
		"a second one is body":     {"---\nname: a\n---\n---\nallowed-tools: Bash\n---\n", "---\nname: a\n---\n---\nallowed-tools: Bash\n---\n"},
		"a blank line comes first": {"\n---\nallowed-tools: Bash\n---\n", "---\n---\n\n---\nallowed-tools: Bash\n---\n"},
	} {
		if got := string(skillText([]byte(tc.in))); got != tc.want {
			t.Errorf("%s:\ngot  %q\nwant %q", name, got, tc.want)
		}
	}
}

func TestRefusalReason(t *testing.T) {
	const def = "refused"
	for meta, want := range map[string]string{
		``:                                    def,
		`"use git diff"`:                      "use git diff",
		`"   "`:                               def,
		`42`:                                  def,
		`"` + strings.Repeat("x", 3000) + `"`: strings.Repeat("x", 2000),
	} {
		m := acp.Meta{}
		if meta != "" {
			m[MetaReason] = json.RawMessage(meta)
		}
		if got := refusalReason(m, def); got != want {
			t.Errorf("%.20s: got %.20q", meta, got)
		}
	}
}
