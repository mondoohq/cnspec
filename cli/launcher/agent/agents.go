// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package agent lets `cnspec agent` hand a request to an AI coding agent installed
// on this machine, over the Agent Client Protocol (ACP,
// https://agentclientprotocol.com). cnspec is the ACP client: the agent runs
// as a child process without a shell, as the user. cnspec grants it no
// terminal and no file system over ACP, and its own tools are off (below),
// so it acts through cnspec's tools, offered as an MCP server. Those tools
// run MQL, which reads what the target exposes, files included; queries
// that run commands wait for the user's approval.
//
// Agents that speak ACP natively are started in their ACP mode. Claude Code,
// Codex and pi are driven through the in-process adapters of
// go.mondoo.com/cnspec/acp/adapter, which present the same ACP agent
// interface, and so is a model server such as Ollama (llm.go,
// adapter_openai.go), with which cnspec runs the conversation and the tool
// calls itself.
//
// Each agent is restricted by its own configuration, generated into the
// launcher's private directory: its built-in tools (files, search, shell,
// web), its other MCP servers, hooks and extensions are off, and it runs in
// an empty working directory, so no project config of the user's folder
// applies. An agent that cannot be restricted that way is not offered
// (Soon).
package agent

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"go.mondoo.com/cnspec/acp/adapter"
)

// Spec is how to start an agent. Keep every agent in Agents.
type Spec struct {
	ID   string // stable id, e.g. "claude"
	Name string // display name
	Bin  string // executable looked up on PATH
	// Args start the agent in its ACP mode; nil for an adapted agent.
	Args []string
	// Adapter names the in-process adapter for an agent without ACP mode.
	Adapter string
	// Skills says how to add the Mondoo Secure Stack skills to this agent.
	Skills string
	// Install is how to install the agent; Note is what to know about it.
	Install, Note string
	// Soon marks an agent cnspec cannot restrict reliably yet: listed as
	// coming soon, never started.
	Soon bool
	// SystemPrompt: the adapter puts the instructions into the agent's
	// system prompt, so the first message does not carry them.
	SystemPrompt bool
	// Config writes the agent's restricting config into dir and returns
	// the environment that points the agent at it.
	Config func(dir string) ([]string, error)
}

// Adapters: the CLIs of go.mondoo.com/cnspec/acp/adapter.
const (
	adapterClaude = adapter.ClaudeCode
	adapterCodex  = adapter.CodexCLI
	adapterPi     = adapter.PiCLI
)

// Agents are the agents `cnspec agent` can talk to, in the order offered.
var Agents = []Spec{
	{
		ID: "claude", Name: "Claude Code", Bin: "claude", Adapter: adapterClaude,
		Skills:  "in Claude Code: /plugin marketplace add mondoohq/secure-stack",
		Install: "npm install -g @anthropic-ai/claude-code",
	},
	{
		ID: "codex", Name: "Codex", Bin: "codex", Adapter: adapterCodex,
		Skills:  "copy skills/ from github.com/mondoohq/secure-stack to ~/.agents/skills",
		Install: "npm install -g @openai/codex",
	},
	{
		// no ACP mode: driven over its RPC mode; skills are off
		ID: "pi", Name: "pi", Bin: "pi", Adapter: adapterPi, SystemPrompt: true,
		Install: "npm install -g @earendil-works/pi-coding-agent",
		Note:    "uses the provider and model of pi's settings",
	},
	{
		// extensions are off (-e none), so the Secure Stack extension is too
		ID: "gemini", Name: "Gemini CLI", Bin: "gemini",
		Args:    []string{"--acp", "--allowed-mcp-server-names", "cnspec", "-e", "none"},
		Install: "npm install -g @google/gemini-cli",
		Note:    "needs Gemini CLI 0.33 or later, which has --acp",
		Config:  geminiConfig,
	},
	{
		// Its project config can switch tools back on, and the settings
		// that would stop that are experimental.
		ID: "opencode", Name: "opencode", Bin: "opencode", Args: []string{"acp"},
		Soon: true,
	},
}

// geminiSettings turns off Gemini CLI's built-in tools, hooks, skills and
// telemetry, and allows only the cnspec MCP server. As system settings it
// overrides the user's and the workspace's (tools.core and mcp.allowed
// replace, an empty tools.core means no built-in tool); workspace settings
// are not read at all (GEMINI_CLI_TRUST_WORKSPACE=false).
const geminiSettings = `{
  "tools": {"core": [], "exclude": ["run_shell_command", "web_fetch", "google_web_search", "write_file", "replace", "read_file",
    "read_many_files", "list_directory", "glob", "search_file_content", "save_memory"]},
  "mcp": {"allowed": ["cnspec"]},
  "hooksConfig": {"enabled": false},
  "skills": {"enabled": false},
  "telemetry": {"enabled": false},
  "privacy": {"usageStatisticsEnabled": false}
}`

func geminiConfig(dir string) ([]string, error) {
	path := filepath.Join(dir, "gemini-settings.json")
	if err := writeConfig(path, []byte(geminiSettings)); err != nil {
		return nil, err
	}
	return []string{"GEMINI_CLI_SYSTEM_SETTINGS_PATH=" + path, "GEMINI_CLI_TRUST_WORKSPACE=false"}, nil
}

// writeConfig writes a generated config, replacing the last one.
func writeConfig(path string, data []byte) error {
	_ = os.Remove(path)
	return writePrivate(path, data)
}

// Found is an agent installed on this machine.
type Found struct {
	Spec
	Path string
	// SkillsInstalled reports whether the Secure Stack skills were found for
	// this agent.
	SkillsInstalled bool
	// LLM is the model server, for a server cnspec talks to directly.
	LLM *LLM
	// Model is the provider and model the agent uses, where cnspec can
	// tell: "ollama/qwen3.5:4b" for pi.
	Model string
}

// Detect returns the agents whose executable is on the given PATH, in the
// order of Agents. home is the user's home directory, for the skills check.
func Detect(pathEnv, home string) []Found {
	var out []Found
	for _, s := range Agents {
		if s.Soon {
			continue
		}
		if p := lookPath(s.Bin, pathEnv); p != "" {
			f := Found{Spec: s, Path: p, SkillsInstalled: skillsInstalled(s.ID, home)}
			if s.ID == "pi" {
				f.Model = piModel(home)
			}
			out = append(out, f)
		}
	}
	return out
}

// lookPath finds an executable in pathEnv, like exec.LookPath but without
// reading the process environment, so tests can pass their own.
func lookPath(bin, pathEnv string) string {
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue // a relative PATH entry would run files from the working directory
		}
		names := []string{bin}
		if runtime.GOOS == "windows" {
			names = []string{bin + ".exe", bin + ".cmd"}
		}
		for _, n := range names {
			p := filepath.Join(dir, n)
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() && (runtime.GOOS == "windows" || fi.Mode()&0o111 != 0) {
				return p
			}
		}
	}
	return ""
}

// The posture skills of github.com/mondoohq/secure-stack, which drive cnspec.
var secureStackSkills = []string{"secure-os", "secure-cloud", "secure-saas", "secure-ai-services", "secure-pipeline"}

// skillsInstalled looks where each agent loads the Secure Stack skills from.
func skillsInstalled(id, home string) bool {
	if home == "" {
		return false
	}
	anySkill := func(dirs ...string) bool {
		for _, d := range dirs {
			for _, s := range secureStackSkills {
				if _, err := os.Stat(filepath.Join(d, s, "SKILL.md")); err == nil {
					return true
				}
			}
		}
		return false
	}
	switch id {
	case "claude":
		data, err := os.ReadFile(filepath.Join(home, ".claude", "plugins", "installed_plugins.json"))
		if err == nil && strings.Contains(string(data), "@secure-stack") {
			return true
		}
		return anySkill(filepath.Join(home, ".claude", "skills"))
	case "codex":
		return anySkill(filepath.Join(home, ".agents", "skills"), filepath.Join(home, ".codex", "skills"))
	case "gemini":
		return false // cnspec starts it without extensions (-e none)
	case "opencode":
		return anySkill(filepath.Join(home, ".config", "opencode", "skills"), filepath.Join(home, ".agents", "skills"),
			filepath.Join(home, ".claude", "skills"))
	}
	return false
}

// command is the process an agent runs as: the native ACP mode, or the CLI
// mode its adapter drives, in the empty working directory under dir, with
// its restricting config, in a process group of its own.
func command(f Found, dir string, args ...string) (*exec.Cmd, error) {
	cmd := exec.Command(f.Path, append(append([]string{}, f.Args...), args...)...)
	cmd.Dir = WorkDir(dir)
	if f.Config != nil {
		env, err := f.Config(dir)
		if err != nil {
			return nil, err
		}
		cmd.Env = append(os.Environ(), env...)
	}
	// a child the agent started may hold its output open after it is
	// killed; stop waiting for it
	cmd.WaitDelay = 2 * time.Second
	ownGroup(cmd)
	return cmd, nil
}

// piDir is pi's config directory: PI_CODING_AGENT_DIR, else ~/.pi/agent.
func piDir(home string) string {
	if d := os.Getenv("PI_CODING_AGENT_DIR"); d != "" {
		return d
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".pi", "agent")
}

// piModel is the provider and model pi uses by default, from its settings:
// "ollama/qwen3.5:4b", or "".
func piModel(home string) string {
	data, err := os.ReadFile(filepath.Join(piDir(home), "settings.json"))
	if err != nil {
		return ""
	}
	var s struct{ DefaultProvider, DefaultModel string }
	if json.Unmarshal(data, &s) != nil || s.DefaultModel == "" {
		return ""
	}
	if s.DefaultProvider == "" {
		return s.DefaultModel
	}
	return s.DefaultProvider + "/" + s.DefaultModel
}
