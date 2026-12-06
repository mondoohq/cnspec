// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"go.mondoo.com/cnspec/cli/launcher/agent"
)

// The agents panel says which coding agents cnspec works with, which are
// installed and how to install the others; Check again looks for them
// again, so a freshly installed agent shows up without a restart. /agent,
// or a tap on "✦ Connect an agent", opens it.

// agentsState is the panel's state and its tap targets as drawn.
type agentsState struct {
	from  screen
	note  string // what the last Check again found
	hits  []hit
	focus int // 0 Check again, 1 Back
	top   int // where the wheel scrolled the panel to
}

// openAgents shows the panel.
func (m *model) openAgents() tea.Cmd {
	if m.screen != screenAgents {
		m.agents = agentsState{from: m.screen}
	}
	m.screen, m.dockFocus = screenAgents, false
	return nil
}

// detectAgents looks for the agents on this machine.
func (m *model) detectAgents() []agent.Found {
	if m.detect != nil {
		return m.detect()
	}
	found, hints := findAgents()
	m.agent.llmHints = hints
	return found
}

// findAgents finds the coding agents on PATH and the model servers on this
// machine, or the one the user named; hints say how to start the others.
// Tests replace it: they never see the machine's agents or servers.
var findAgents = func() ([]agent.Found, []string) {
	home, _ := os.UserHomeDir()
	found := agent.Detect(os.Getenv("PATH"), home)
	probe := agent.DetectLLM(context.Background(), os.Getenv, os.Getenv("PATH"))
	return append(found, probe.Found...), probe.Hints
}

// checkAgents looks again and says what changed.
func (m *model) checkAgents() {
	a := m.agent
	before := map[string]bool{}
	for _, f := range a.found {
		before[f.ID] = true
	}
	found := m.detectAgents()
	var added []string
	for _, f := range found {
		if !before[f.ID] {
			added = append(added, f.Name)
		}
	}
	if a.session == nil {
		a.setFound(found)
	}
	switch {
	case len(added) > 0:
		m.agents.note = "Found " + strings.Join(added, ", ") + ". Ask cnspec in the chat."
	case len(found) > 0:
		m.agents.note = "All set: " + found[0].Name + " is ready."
	default:
		m.agents.note = "Nothing new yet. Install one, then Check again."
	}
}

// closeAgents goes back to where the panel was opened.
func (m *model) closeAgents() {
	m.screen = m.agents.from
	if m.screen == screenAgents || m.screen == screenForm || m.screen == screenConn {
		m.screen = screenHome
	}
}

func (m *model) agentsScreen() string {
	w, h := m.frameSize()
	m.sizeFlags()
	compact := small(w, h)
	a := m.agent
	title := "Agents"
	if a.none() {
		title = connectText
	}
	head := m.header(w, compact, "Agents", []string{homeCrumb, "Agents"},
		styleDim.Render("Ask cnspec through a coding agent on this machine"))
	p := newPanel(w)
	p.wrap(title, styleTitle.Render, "")
	p.add("")
	p.wrap("cnspec works with Claude Code, Codex, pi and Gemini CLI, or with a model server such as Ollama. Install one and it shows up here.", styleStrong.Render, "")
	p.add("")
	for _, s := range agent.Agents {
		i := slices.IndexFunc(a.found, func(f agent.Found) bool { return f.ID == s.ID })
		if s.Soon {
			p.add(styleDim.Render("○ "+s.Name+" · coming soon"), "")
			continue
		}
		if i >= 0 {
			line := styleOK.Render("● ") + styleStrong.Render(s.Name) + styleDim.Render(" · ready")
			if a.current().ID == s.ID {
				line += styleDim.Render(" · in use")
			} else {
				line += styleDim.Render(" · ") + styleAccent.Render("Use ›")
				p.tap(0, p.inner, fmt.Sprintf("pick:%d", i))
			}
			p.add(line)
		} else {
			p.add(styleAccent.Render("○ ") + styleStrong.Render(s.Name))
			p.wrap(s.Install, styleKey.Render, "  ")
		}
		if s.Note != "" {
			p.wrap(s.Note, styleDim.Render, "  ")
		}
		p.add("")
	}
	m.modelServers(p)
	if m.agents.note != "" {
		p.wrap(m.agents.note, styleAccent.Render, "")
		p.add("")
	}
	if a.none() { // what cnspec does without one
		p.add(styleSection.Render("WITHOUT AN AGENT"))
		for _, d := range direct {
			p.tap(0, p.inner, "direct:"+d.act)
			p.line(styleAccent.Render(d.label+" ›") + styleDim.Render("  "+d.how))
		}
		p.add("")
	}
	p.buttons(m.agents.focus, true, []struct{ label, act string }{{"Check again", "check"}, {headerBack, "close"}})
	keys := []keyHelp{{"enter", map[int]string{0: "check again", 1: "back"}[m.agents.focus], 10}, {"←→", "button", 8}, {"tab", "next", 6}}
	keys = append(keys, m.escHelp()...)
	keys = append(keys, keyHelp{"ctrl+c", "quit", 5})
	// on a short screen the buttons stay: the list gives way
	p.top = &m.agents.top
	lines, hits := p.draw(head, w, h, "Agents", true, footerShown(h), compact, keys, 1)
	m.agents.hits = hits
	return strings.Join(lines, "\n")
}

// agentsKey handles a key on the panel.
func (m *model) agentsKey(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "left":
		m.agents.focus = 0
	case "right":
		m.agents.focus = 1
	case "tab", "shift+tab":
		m.agents.focus = 1 - m.agents.focus
	case "/": // the commands, from the screen under it
		m.closeAgents()
		return m.typeInDock("/")
	case "enter", " ":
		if m.agents.focus == 0 {
			m.checkAgents()
		} else {
			m.closeAgents()
		}
	}
	return nil
}

// agentsMouse handles a tap on the panel.
func (m *model) agentsMouse(msg tea.MouseMsg) tea.Cmd {
	if step := wheel(msg); step != 0 {
		m.agents.top += step
		return nil
	}
	if !isClick(msg) {
		return nil
	}
	h, ok := hitAt(m.agents.hits, msg.X, msg.Y)
	if !ok {
		return nil
	}
	switch act, n := h.arg(); act {
	case "check":
		m.agents.focus = 0
		m.checkAgents()
	case "pick":
		cmd := m.switchAgent(m.agent.found[n].ID)
		m.closeAgents()
		return cmd
	case "direct":
		m.closeAgents()
		return m.directAct(h.act[len("direct:"):])
	default:
		m.closeAgents()
	}
	return nil
}

// direct are what the user can do without an agent, as the agents panel
// lists them.
var direct = []struct{ label, how, act string }{
	{"Scan a remote host", "/scan ssh, or the Remote host (SSH) card", "ssh"},
	{"Scan this computer", "/scan local, or the This computer card", "local"},
	{"Query this computer with MQL", "/mql, or m on a target", "mql"},
}

// directAct does one of direct.
func (m *model) directAct(act string) tea.Cmd {
	switch act {
	case "ssh", "local":
		return m.slash("/scan " + act)
	case "mql":
		return m.slash("/mql")
	}
	return nil
}

// modelServers lists the model servers cnspec talks to directly: those
// that answer, with their model and where data goes, and how to start the
// others.
func (m *model) modelServers(p *panel) {
	a := m.agent
	p.add(styleSection.Render("MODEL SERVERS"))
	shown := false
	for i, f := range a.found {
		if f.LLM == nil {
			continue
		}
		shown = true
		line := styleOK.Render("● ") + styleStrong.Render(f.Name) + styleDim.Render(" · "+f.LLM.Model)
		if a.current().ID == f.ID {
			line += styleDim.Render(" · in use")
		} else {
			line += styleDim.Render(" · ") + styleAccent.Render("Use ›")
			p.tap(0, p.inner, fmt.Sprintf("pick:%d", i))
		}
		p.add(line)
		if len(f.LLM.Models) > 1 {
			var names []string
			for _, md := range f.LLM.Models {
				names = append(names, md.Name)
			}
			p.wrap("models with tools: "+strings.Join(names, ", ")+" (/agent "+f.ID+" <model>)", styleDim.Render, "  ")
		}
		if n := f.LLM.Note(); n != "" {
			p.wrap(n, styleWarn.Render, "  ")
		}
	}
	for _, h := range a.llmHints {
		shown = true
		p.wrap(h, styleAccent.Render, "")
	}
	if !shown {
		p.wrap("Ollama, LM Studio or llama.cpp on this machine show up here once their server runs; "+
			"another server is used when you set "+agent.EnvLLMBaseURL+" (and "+agent.EnvLLMModel+", "+agent.EnvLLMKeyEnv+").", styleDim.Render, "")
	}
	p.add("")
}
