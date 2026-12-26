// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package adapter

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	acp "github.com/coder/acp-go-sdk"
	"gopkg.in/yaml.v3"
)

// The _meta keys of the adapters' extension to ACP. A client that does not
// send them gets the adapters' default behavior.
const (
	// MetaAgent, in session/new or session/resume, is an agent definition
	// (AgentDefinition) for the session. In the agent capabilities it is
	// {"fields": [...]}, the definition's fields the adapter applies.
	MetaAgent = "mondoo.com/agent"
	// MetaReason, in a session/request_permission answer, is a string the
	// adapter gives the agent as the reason a tool call was refused.
	MetaReason = "mondoo.com/reason"
	// MetaRun, in a session/prompt answer, holds the turn's timings:
	// {durationMs, durationApiMs, numTurns}, as far as the agent reports them.
	MetaRun = "mondoo.com/run"
)

// skillsPlugin is the name of the plugin the Claude adapter builds from a
// session's skills; the model calls them as "<skillsPlugin>:<name>".
const skillsPlugin = "acp-skills"

// maxSkillBytes bounds one skill's copied files.
const maxSkillBytes = 5 << 20

var (
	agentNameRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	agentModelRe = regexp.MustCompile(`^[A-Za-z0-9._:/-]+$`)
)

// AgentDefinition is the agent a client asks a session to run as, sent as
// session/new's _meta[MetaAgent]. It can only narrow what the session may do:
// the permission policy still decides every tool call, tools can only be
// removed, and skills are instructions only. Each adapter lists the fields it
// applies in its initialize answer's agent capabilities.
type AgentDefinition struct {
	Name         string          `json:"name"`
	Description  string          `json:"description,omitempty"`
	Prompt       string          `json:"prompt"`
	Tools        *[]string       `json:"tools,omitempty"` // nil: the adapter's default set
	Model        string          `json:"model,omitempty"`
	MaxTurns     int             `json:"maxTurns,omitempty"`
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
	Skills       *Skills         `json:"skills,omitempty"`
}

// Meta is the definition as session/new's _meta.
func (d AgentDefinition) Meta() (acp.Meta, error) {
	b, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	return acp.Meta{MetaAgent: b}, nil
}

// Skills are skills a session loads: the named subdirectories of Dir, each
// with a SKILL.md.
type Skills struct {
	Dir   string   `json:"dir"`
	Names []string `json:"names"`
}

// agentFieldsMeta is the capability that lists the fields an adapter applies.
func agentFieldsMeta(fields ...string) acp.Meta {
	b, _ := json.Marshal(map[string]any{"fields": fields})
	return acp.Meta{MetaAgent: b}
}

func invalidAgent(field, msg string) error {
	return acp.NewInvalidParams(map[string]any{"error": fmt.Sprintf("%s.%s: %s", MetaAgent, field, msg), "field": field})
}

// parseAgentDef reads and validates the agent definition in meta. It returns
// nil when there is none. tools are the tool names the adapter offers.
func parseAgentDef(meta acp.Meta, tools []string) (*AgentDefinition, error) {
	raw, ok := meta[MetaAgent]
	if !ok || len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var d AgentDefinition
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return nil, acp.NewInvalidParams(map[string]any{"error": fmt.Sprintf("%s: %v", MetaAgent, err)})
	}
	if !agentNameRe.MatchString(d.Name) {
		return nil, invalidAgent("name", "must match [a-z0-9][a-z0-9-]{0,63}")
	}
	if strings.TrimSpace(d.Prompt) == "" {
		return nil, invalidAgent("prompt", "is required")
	}
	if d.Tools != nil {
		seen := map[string]bool{}
		for _, t := range *d.Tools {
			if !slices.Contains(tools, t) {
				return nil, invalidAgent("tools", fmt.Sprintf("%q is not one of %s", t, strings.Join(tools, ", ")))
			}
			if seen[t] {
				return nil, invalidAgent("tools", fmt.Sprintf("%q is listed twice", t))
			}
			seen[t] = true
		}
	}
	if d.Model != "" && !agentModelRe.MatchString(d.Model) {
		return nil, invalidAgent("model", "must match [A-Za-z0-9._:/-]+")
	}
	if d.MaxTurns < 0 {
		return nil, invalidAgent("maxTurns", "must be a positive integer")
	}
	if len(d.OutputSchema) > 0 {
		var obj map[string]any
		if json.Unmarshal(d.OutputSchema, &obj) != nil {
			return nil, invalidAgent("outputSchema", "must be a JSON object")
		}
	}
	if d.Skills != nil {
		if !filepath.IsAbs(d.Skills.Dir) {
			return nil, invalidAgent("skills.dir", "must be an absolute directory")
		}
		if len(d.Skills.Names) == 0 {
			return nil, invalidAgent("skills.names", "names no skill")
		}
		for _, n := range d.Skills.Names {
			if !agentNameRe.MatchString(n) {
				return nil, invalidAgent("skills.names", fmt.Sprintf("%q must match [a-z0-9][a-z0-9-]{0,63}", n))
			}
			st, err := os.Lstat(filepath.Join(d.Skills.Dir, n, "SKILL.md"))
			if err != nil || !st.Mode().IsRegular() {
				return nil, invalidAgent("skills.names", fmt.Sprintf("%q has no SKILL.md in %s", n, d.Skills.Dir))
			}
		}
	}
	return &d, nil
}

// buildSkillsPlugin builds, under dir, a Claude plugin that holds nothing but
// the definition's skills: a manifest and a copy of each skill's regular files
// and directories. Symlinks and special files are skipped, so a skill cannot
// bring a file from outside its directory, and nothing but skills/ is copied,
// so no hook, MCP server, command or agent reaches the CLI. A SKILL.md keeps
// only its descriptive frontmatter (skillFields). It returns the plugin's
// directory.
func buildSkillsPlugin(dir string, s *Skills) (string, error) {
	root := filepath.Join(dir, skillsPlugin)
	if err := os.MkdirAll(filepath.Join(root, ".claude-plugin"), 0o700); err != nil {
		return "", err
	}
	manifest, _ := json.Marshal(map[string]string{
		"name": skillsPlugin, "version": "0.0.0", "description": "skills for this session",
	})
	if err := os.WriteFile(filepath.Join(root, ".claude-plugin", "plugin.json"), manifest, 0o600); err != nil {
		return "", err
	}
	for _, name := range s.Names {
		if err := copySkill(filepath.Join(s.Dir, name), filepath.Join(root, "skills", name)); err != nil {
			return "", invalidAgent("skills.names", fmt.Sprintf("%q: %v", name, err))
		}
	}
	return root, nil
}

func copySkill(src, dst string) error {
	st, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s is not a directory", src)
	}
	var total int64
	return filepath.WalkDir(src, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case e.IsDir():
			return os.MkdirAll(target, 0o700)
		case !e.Type().IsRegular():
			return nil // symlinks and special files stay behind
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if total += info.Size(); total > maxSkillBytes {
			return fmt.Errorf("larger than %d MB", maxSkillBytes>>20)
		}
		if err := copyRegular(path, target); err != nil {
			return err
		}
		if strings.EqualFold(rel, "SKILL.md") {
			b, err := os.ReadFile(target)
			if err != nil {
				return err
			}
			return os.WriteFile(target, skillText(b), 0o600)
		}
		return nil
	})
}

// skillFields are the frontmatter fields a copied SKILL.md keeps: the ones
// that describe the skill. The others change what the session may do or how it
// runs (allowed-tools, hooks, model, context, agent), which is the client's to
// decide.
var skillFields = []string{"name", "description", "when_to_use", "argument-hint", "arguments", "disable-model-invocation", "user-invocable"}

// skillFrontmatter matches a SKILL.md's frontmatter as Claude Code does.
var skillFrontmatter = regexp.MustCompile(`^\x{FEFF}?---\s*\n([\s\S]*?)---\s*\n?`)

// skillEnd ends a frontmatter for the CLI, wherever it stands, also in the
// middle of a line (see skillFrontmatter).
var skillEnd = regexp.MustCompile(`-{3,}`)

// skillText is a SKILL.md with only the skillFields of its frontmatter. The
// result always starts with a frontmatter, so nothing in the body is read as
// one.
func skillText(md []byte) []byte {
	front, body := "", md
	if m := skillFrontmatter.FindSubmatchIndex(md); m != nil {
		front, body = string(md[m[2]:m[3]]), md[m[1]:]
	}
	var all map[string]any
	if yaml.Unmarshal([]byte(front), &all) != nil {
		// Not YAML, such as an unquoted ": " in the description, which the CLI
		// accepts: take the one-line fields as they are.
		all = map[string]any{}
		for _, l := range strings.Split(front, "\n") {
			if k, v, ok := strings.Cut(l, ":"); ok {
				all[k] = strings.TrimSpace(v)
			}
		}
	}
	kept := map[string]any{}
	for _, f := range skillFields {
		if v, ok := all[f]; ok {
			kept[f] = v
		}
	}
	out := []byte("---\n")
	if len(kept) > 0 {
		b, _ := yaml.Marshal(kept) // values that came from YAML
		out = append(out, skillEnd.ReplaceAll(b, []byte("--"))...)
	}
	return append(append(out, "---\n"...), body...)
}

// copyRegular copies a regular file, refusing one that was swapped for
// something else after the walk saw it.
func copyRegular(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", src)
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, io.LimitReader(in, maxSkillBytes+1)); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// refusalReason is the reason a client gave for refusing a tool call, or def.
func refusalReason(meta acp.Meta, def string) string {
	var why string
	if raw, ok := meta[MetaReason]; ok && json.Unmarshal(raw, &why) == nil {
		why = strings.TrimSpace(why)
		if len(why) > 2000 {
			why = why[:2000]
		}
		if why != "" {
			return why
		}
	}
	return def
}

// runMeta is the PromptResponse _meta with a turn's timings; zero values are
// left out.
func runMeta(durationMs, durationAPIMs int64, numTurns int) acp.Meta {
	run := map[string]any{}
	if durationMs > 0 {
		run["durationMs"] = durationMs
	}
	if durationAPIMs > 0 {
		run["durationApiMs"] = durationAPIMs
	}
	if numTurns > 0 {
		run["numTurns"] = numTurns
	}
	if len(run) == 0 {
		return nil
	}
	b, _ := json.Marshal(run)
	return acp.Meta{MetaRun: b}
}
