// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// conversation fills the dock with n messages of every kind: questions,
// markdown answers, tool calls, queries with result tables, notes.
func conversation(m *model, n int) {
	rows := make([]string, 0, 40)
	for i := range 40 {
		rows = append(rows, fmt.Sprintf(`{"name":"pkg%02d","version":"1.%d.0"}`, i, i))
	}
	table := "[" + strings.Join(rows, ",") + "]"
	answer := "## Findings\n\nThe host has **3 failing checks**:\n\n- `sshd` permits root login\n- the firewall is off\n- packages are out of date\n\n| check | severity |\n| --- | --- |\n| ssh | high |\n| firewall | medium |\n\nRun `/scan` to check again."
	a := m.agent
	for i := 0; len(a.entries) < n; i++ {
		a.entries = append(a.entries,
			chatEntry{kind: chatUser, text: fmt.Sprintf("question %d: what is wrong with this host and how do I fix it?", i)},
			chatEntry{kind: chatTool, id: "a", text: "mcp__cnspec__search"},
			chatEntry{kind: chatTool, id: "b", text: "mcp__cnspec__findings"},
			chatEntry{kind: chatMQL, text: "packages { name version }", byAgent: true, summary: "40 rows"},
			chatEntry{kind: chatMQL, text: "packages { name version }"},
			chatEntry{kind: chatResult, text: table},
			chatEntry{kind: chatAgent, text: answer},
			chatEntry{kind: chatNote, text: "the agent opened the SSH form"},
		)
	}
	a.entries = a.entries[:n]
}

func benchTranscript(b *testing.B, w, h int) {
	m, _ := agentModel(b)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	conversation(m, 200)
	m.agent.expanded, m.dockFocus = true, true
	m.View()
	b.ResetTimer()
	for range b.N {
		m.View()
	}
}

// A frame with 200 messages in the expanded dock.
func BenchmarkTranscript140(b *testing.B) { benchTranscript(b, 140, 45) }
func BenchmarkTranscript49(b *testing.B)  { benchTranscript(b, 49, 45) }

// The mouse moving over the dock.
func BenchmarkMouseMotion(b *testing.B) {
	m, _ := agentModel(b)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	conversation(m, 200)
	m.agent.expanded = true
	m.View()
	b.ResetTimer()
	for i := range b.N {
		m.Update(tea.MouseMsg{X: i % 140, Y: 20, Action: tea.MouseActionMotion, Button: tea.MouseButtonNone})
	}
}

// A frame of a scan of 10,000 assets.
func BenchmarkProgress10k(b *testing.B) {
	m, _ := agentModel(b)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	var s strings.Builder
	s.WriteString(`{"seq":1,"time":"t","event":"scan_start","version":1}` + "\n")
	for i := range 10000 {
		fmt.Fprintf(&s, `{"seq":%d,"time":"t","event":"asset_added","index":"a%d","name":"host-%05d.example.com","platform":"ubuntu","num":%d}`+"\n", i+2, i, i, 10000-i)
		if i%3 == 0 {
			fmt.Fprintf(&s, `{"seq":%d,"time":"t","event":"asset_done","index":"a%d","num":%d,"state":"completed","score":"B","done":%d,"total":10000}`+"\n", i+2, i, 10000-i, i/3)
		}
	}
	runningScan(b, m, s.String())
	m.View()
	b.ResetTimer()
	for range b.N {
		m.View()
	}
}

// Reading the stream of a scan of 10,000 assets.
func BenchmarkProgressRead10k(b *testing.B) {
	var s strings.Builder
	s.WriteString(`{"seq":1,"time":"t","event":"scan_start","version":1}` + "\n")
	for i := range 10000 {
		fmt.Fprintf(&s, `{"seq":%d,"time":"t","event":"asset_added","index":"a%d","name":"host-%05d","platform":"ubuntu","num":%d}`+"\n", i+2, i, i, 10000-i)
	}
	stream := s.String()
	b.ResetTimer()
	for range b.N {
		p := &progressState{}
		p.read(strings.NewReader(stream), make(chan tea.Msg, 1))
	}
}
