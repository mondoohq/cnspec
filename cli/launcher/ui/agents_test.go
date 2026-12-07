// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

// noAgentModel is `cnspec agent` on a machine without a coding agent.
func noAgentModel(t *testing.T, w, h int) *model {
	t.Helper()
	catalog := forms.Catalog(forms.Embedded())
	m := newModel(catalog, Options{})
	m.setAgent(newAgentUI(agent.Detect(t.TempDir(), t.TempDir()), catalog, "/bin/cnspec"))
	require.True(t, m.agent.none(), "an empty PATH has no agents")
	m.detect = func() []agent.Found { return nil }
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return m
}

// friendly checks the wording rules of what cnspec says about agents.
func friendly(t *testing.T, s string) {
	t.Helper()
	plain := strings.ToLower(ansi.Strip(s))
	for _, word := range []string{"error", "missing", "not found", "✗", "failed"} {
		assert.NotContains(t, plain, word)
	}
	assert.NotContains(t, s, "\x1b[31m", "no red")
}

func TestNoAgentDock(t *testing.T) {
	m := noAgentModel(t, 140, 45)
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "─ MQL · Connect an agent › ─", "MQL, and the invite to ask")
	assert.Contains(t, view, "Query This computer with MQL, e.g. packages { name }")
	assert.True(t, m.agent.mql, "without an agent the chat runs MQL")
	friendly(t, m.View())

	// the slash menu has cnspec's commands, without the conversation's
	m.Update(key("tab"))
	for _, r := range "/" {
		m.Update(key(string(r)))
	}
	names := cmdNames(m.agent.menuItems())
	assert.Contains(t, names, "scan")
	assert.Contains(t, names, "mql")
	assert.NotContains(t, names, "new")
	assert.NotContains(t, ansi.Strip(m.View()), "commands show once it has started")
	m.agent.input = ""

	// /help marks what needs an agent
	runLine(m, "/help")
	assert.Contains(t, dockText(m), "/new · start a new conversation (with an agent)")
	assert.Contains(t, dockText(m), "to ask cnspec, connect a coding agent: /agent shows how.")

	// MQL works: the dock runs what is typed
	ran := fakeShell(t, m)
	require.NotNil(t, m.shell.active, "this computer, from the start")
	m.agent.input = "users { name }"
	m.agent.mql = true
	drive(m, m.send())
	assert.Equal(t, []string{"users { name }"}, *ran)

	// ctrl+t stays in MQL and says how to ask; the invite opens the panel,
	// and what was typed waits in the prompt
	m.dockFocus = true
	m.Update(key("ctrl+t"))
	assert.True(t, m.agent.mql)
	assert.Contains(t, dockText(m), "connect an agent")
	m.agent.input = "what is open on this box?"
	tap(t, m, "agents")
	assert.Equal(t, screenAgents, m.screen)
	assert.Contains(t, ansi.Strip(m.View()), connectText)
	assert.Equal(t, "what is open on this box?", m.agent.input)
	friendly(t, dockText(m))
}

func TestNoAgentResults(t *testing.T) {
	m := noAgentModel(t, 140, 45)
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	m.showResults(coll)
	failingCheck(t, m)
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "a ask")
	m.Update(key("a"))
	assert.Equal(t, screenAgents, m.screen, "a opens the agents panel")
	m.Update(key("esc"))
	assert.Equal(t, screenHome, m.screen, "esc goes back where it was")
	assert.NotNil(t, m.checkOnScreen(), "the check is still open")
}

func TestAgentsPanel(t *testing.T) {
	for _, sz := range append([][2]int{{140, 45}}, phoneSizes...) {
		m := noAgentModel(t, sz[0], sz[1])
		runLine(m, "/agent")
		require.Equal(t, screenAgents, m.screen)
		view := m.View()
		checkStack(t, "agents", m)
		plain := ansi.Strip(view)
		assert.Contains(t, plain, "Check again", "%v", sz)
		friendly(t, view)
		if sz[0] >= 100 {
			for _, want := range []string{"cnspec works with Claude Code, Codex, pi and Gemini CLI, or with a model server such as Ollama.",
				"npm install -g @anthropic-ai/claude-code", "--acp"} {
				assert.Contains(t, strings.Join(strings.Fields(plain), " "), want, "%v", sz)
			}
		}
	}

	// Check again finds a freshly installed agent: the dock asks it
	m := noAgentModel(t, 140, 45)
	runLine(m, "/agent")
	m.Update(key("enter"))
	assert.Contains(t, ansi.Strip(m.View()), "Nothing new yet. Install one, then Check again.")
	m.detect = func() []agent.Found { return []agent.Found{{Spec: agent.Agents[0], Path: "/usr/local/bin/claude"}} }
	m.View()
	var check hit
	for _, h := range m.agents.hits {
		if h.act == "check" {
			check = h
		}
	}
	m.Update(click(check.x0, check.y))
	assert.Contains(t, ansi.Strip(m.View()), "Found Claude Code. Ask cnspec in the chat.")
	assert.Contains(t, ansi.Strip(m.View()), "● Claude Code · ready")
	assert.False(t, m.agent.none())
	m.Update(key("esc"))
	m.Update(key("ctrl+e"))
	view := ansi.Strip(m.View())
	assert.NotContains(t, view, "via claude", "the dock's title stays clean")
	assert.NotContains(t, view, "Ask Claude Code")
	openMenu(t, m)
	assert.Contains(t, ansi.Strip(m.View()), "agent    via claude", "the target menu names the agent")
	x, y := find(t, m.View(), "via claude")
	drive(m, func() tea.Cmd { _, c := m.Update(click(x, y)); return c }())
	assert.Equal(t, screenAgents, m.screen, "a tap on it opens the agents")
}

// scriptAgent is an agent on this machine that runs a shell script.
func scriptAgent(t *testing.T, m *model, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts")
	}
	p := filepath.Join(t.TempDir(), "quick-agent")
	require.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0o755))
	catalog := forms.Catalog(forms.Embedded())
	a := newAgentUI([]agent.Found{{Spec: agent.Spec{ID: "quick", Name: "Quick Agent", Bin: "quick-agent", Args: []string{}}, Path: p}},
		catalog, "/bin/cnspec")
	m.setAgent(a)
	t.Cleanup(a.close)
}

// askAndWait asks and delivers what the start returns.
func askAndWait(t *testing.T, m *model, text string) {
	t.Helper()
	m.dockFocus = true
	m.agent.input = text
	cmd := m.send()
	require.NotNil(t, cmd)
	msg := cmd()
	m.Update(msg)
}

func TestAgentExitsAtOnce(t *testing.T) {
	m := noAgentModel(t, 140, 45)
	scriptAgent(t, m, `echo "quick-agent: cannot open config" >&2; exit 3`)
	askAndWait(t, m, "hello")
	assert.False(t, m.agent.busy, "never a stuck spinner")
	assert.False(t, m.agent.starting)
	text := dockText(m)
	assert.Contains(t, text, "› hello", "the conversation stays")
	assert.Contains(t, text, "Quick Agent stopped · Restart · Switch · Details ›")
	assert.NotContains(t, text, "cannot open config", "details stay collapsed")
	assert.True(t, m.agent.mql, "the dock falls back to MQL")
	friendly(t, m.View())

	drive(m, tap(t, m, "details:1"))
	assert.Contains(t, dockText(m), "cannot open config", "a tap shows the details")
}

func TestAgentHangsOnInitialize(t *testing.T) {
	old := agent.InitTimeout
	agent.InitTimeout = 300 * time.Millisecond
	t.Cleanup(func() { agent.InitTimeout = old })
	m := noAgentModel(t, 140, 45)
	scriptAgent(t, m, `exec sleep 30`)
	start := time.Now()
	askAndWait(t, m, "hello")
	assert.Less(t, time.Since(start), 10*time.Second)
	assert.False(t, m.agent.busy)
	assert.Contains(t, dockText(m), "Quick Agent stopped")
	m.agent.entries[len(m.agent.entries)-1].open = true
	assert.Contains(t, dockText(m), "did not answer within 300ms")
}

func TestCancelAgentStart(t *testing.T) {
	m := noAgentModel(t, 140, 45)
	scriptAgent(t, m, `exec sleep 30`)
	m.dockFocus = true
	m.agent.input = "hello"
	cmd := m.send()
	require.True(t, m.agent.starting)
	done := make(chan tea.Msg)
	go func() { done <- cmd() }()
	m.Update(key("ctrl+c")) // stop it, rather than quit
	select {
	case msg := <-done:
		m.Update(msg)
	case <-time.After(10 * time.Second):
		t.Fatal("the start did not stop")
	}
	assert.False(t, m.agent.starting)
	assert.False(t, m.agent.busy)
	assert.Contains(t, dockText(m), "stopped")
	assert.NotContains(t, dockText(m), "Quick Agent stopped", "the user stopped it: nothing to restart")
}

// dyingAgent answers initialize and session/new, then its process ends
// during the first answer.
type dyingAgent struct {
	fakeAgent
	dead atomic.Bool
	init error
}

func (d *dyingAgent) Initialize(ctx context.Context, r acp.InitializeRequest) (acp.InitializeResponse, error) {
	if d.init != nil {
		return acp.InitializeResponse{}, d.init
	}
	return d.fakeAgent.Initialize(ctx, r)
}

func (d *dyingAgent) Prompt(context.Context, acp.PromptRequest) (acp.PromptResponse, error) {
	d.dead.Store(true)
	return acp.PromptResponse{}, errors.New("claude exited: panic: runtime error token=sk-ant-0123456789abcdefghijklmnop")
}

func (d *dyingAgent) Exited() bool { return d.dead.Load() }

func dyingModel(t *testing.T, d *dyingAgent) *model {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	m.agent.found[0].Bin = "fake"
	m.agent.open = func(_ agent.Found, _ string, sink agent.Sink) (agent.Agent, error) {
		d.sink = sink
		return d, nil
	}
	return m
}

func TestAgentDiesMidTurn(t *testing.T) {
	d := &dyingAgent{}
	m := dyingModel(t, d)
	runLine(m, "what is wrong here?")
	for i := 0; i < 20 && m.agent.busy && m.agent.session != nil; i++ {
		m.Update(m.agent.wait()())
	}
	text := dockText(m)
	assert.Contains(t, text, "› what is wrong here?")
	assert.Contains(t, text, "Fake Agent stopped")
	assert.Nil(t, m.agent.session, "the session is gone")
	assert.True(t, m.agent.mql)
	for i, e := range m.agent.entries {
		if e.kind == chatDown {
			m.agent.entries[i].open = true
		}
	}
	assert.NotContains(t, dockText(m), "sk-ant-0123456789abcdefghijklmnop", "no secrets in the details")
	assert.Contains(t, dockText(m), "token= ••••")

	// Restart starts it again, without a prompt
	d.dead.Store(false)
	cmd := tap(t, m, "restart")
	require.NotNil(t, cmd)
	m.Update(cmd())
	require.NotNil(t, m.agent.session)
	assert.Contains(t, dockText(m), "Fake Agent is ready")
	assert.False(t, m.agent.mql)
}

func TestAgentNeedsSignIn(t *testing.T) {
	d := &dyingAgent{init: errors.New("Invalid API key · Please run /login")}
	m := dyingModel(t, d)
	runLine(m, "hello")
	assert.Contains(t, dockText(m), "Sign in to Fake Agent: run `fake` once")
	assert.NotContains(t, dockText(m), "Fake Agent stopped")
	friendly(t, m.View())
}

func TestSwitchAfterStop(t *testing.T) {
	d := &dyingAgent{init: errors.New("boom")}
	m := dyingModel(t, d)
	m.agent.found = append(m.agent.found, agent.Found{Spec: agent.Spec{ID: "other", Name: "Other Agent"}})
	runLine(m, "hello")
	require.Contains(t, dockText(m), "Fake Agent stopped")
	drive(m, tap(t, m, "switch"))
	assert.Equal(t, "Other Agent", m.agent.current().Name)

	// with one agent, Switch agent shows the panel
	m = dyingModel(t, &dyingAgent{init: errors.New("boom")})
	runLine(m, "hello")
	drive(m, tap(t, m, "switch"))
	assert.Equal(t, screenAgents, m.screen)
}

func TestNoAgentLayouts(t *testing.T) {
	for _, sz := range append([][2]int{{140, 45}}, phoneSizes...) {
		m := noAgentModel(t, sz[0], sz[1])
		m.View()
		checkStack(t, "no agent", m)
		m.Update(key("tab"))
		checkStack(t, "no agent, dock", m)
	}
}

// Model servers are agents too: the panel lists them with their model and
// what to do about the ones that do not run; /agent picks a model.
func TestModelServersInPanel(t *testing.T) {
	m := noAgentModel(t, 140, 45)
	llm := &agent.LLM{BaseURL: "http://127.0.0.1:11434/v1", Model: "qwen3:4b", Native: true,
		Models: []agent.LLMModel{{Name: "qwen3:4b", Context: 40960}, {Name: "llama3.1:8b", Context: 4096}}}
	ollama := agent.Found{Spec: agent.Spec{ID: "ollama", Name: "Ollama", Adapter: "openai"}, LLM: llm}
	m.detect = func() []agent.Found { return []agent.Found{ollama} }
	m.agent.llmHints = []string{"Start Ollama: run `ollama serve`, then Check again."}
	runLine(m, "/agent")
	plain := strings.Join(strings.Fields(ansi.Strip(m.View())), " ")
	assert.Contains(t, plain, "Start Ollama")
	m.checkAgents()
	m.agent.llmHints = nil
	plain = strings.Join(strings.Fields(ansi.Strip(m.View())), " ")
	assert.Contains(t, plain, "MODEL SERVERS")
	assert.Contains(t, plain, "● Ollama · qwen3:4b · in use")
	assert.Contains(t, plain, "models with tools: qwen3:4b, llama3.1:8b (/agent ollama <model>)")
	friendly(t, m.View())

	m.closeAgents()
	runLine(m, "/agent ollama llama3.1:8b")
	assert.Contains(t, dockText(m), "now using Ollama · llama3.1:8b")
	assert.Contains(t, llm.Note(), "small context")
	runLine(m, "/agent ollama gemma3")
	assert.Contains(t, dockText(m), `no model "gemma3" that can use tools`)
	m.goHome()
	m.agent.entries = append(m.agent.entries, chatEntry{kind: chatNote, text: "x"})
	openMenu(t, m)
	assert.Contains(t, ansi.Strip(m.View()), "via ollama · llama3.1:8b")
}
