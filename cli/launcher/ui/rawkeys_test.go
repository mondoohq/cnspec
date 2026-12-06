// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"io"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// probe asks the program, on its own goroutine, for the model's state.
type probe struct{ reply chan probed }

type probed struct {
	input    string
	screen   screen
	focus    bool
	scanning bool
}

// probing wraps the model to answer probes.
type probing struct{ *model }

func (p probing) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if q, ok := msg.(probe); ok {
		q.reply <- probed{p.agent.input, p.screen, p.dockFocus, p.scan != nil}
		return p, nil
	}
	_, cmd := p.model.Update(msg)
	return p, cmd
}

// TestRawKeySequences types into home as a terminal does: the bytes go
// through bubbletea's input reader, with the arrows of normal and
// application cursor mode and the word jumps macOS terminals send for
// option+arrow. On home every key is the chat's: a question that starts
// with s is text, not a scan.
func TestRawKeySequences(t *testing.T) {
	for _, tc := range []struct{ name, seq, want string }{
		{"left", "\x1b[D", "show userZs"},
		{"left, application mode", "\x1bOD", "show userZs"},
		{"option+left (esc b)", "\x1bb", "show Zusers"},
		{"option+left (xterm)", "\x1b[1;3D", "show Zusers"},
		{"ctrl+left", "\x1b[1;5D", "show Zusers"},
		{"home", "\x1b[H", "Zshow users"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := agentModel(t)
			m.Update(tea.WindowSizeMsg{Width: 200, Height: 50})
			r, w := io.Pipe()
			p := tea.NewProgram(probing{m}, tea.WithInput(r), tea.WithOutput(io.Discard), tea.WithoutRenderer())
			done := make(chan struct{})
			go func() {
				_, _ = p.Run()
				close(done)
			}()
			t.Cleanup(func() {
				p.Quit()
				w.Close()
				<-done
			})
			state := func() probed {
				ch := make(chan probed, 1)
				p.Send(probe{ch})
				select {
				case s := <-ch:
					return s
				case <-time.After(2 * time.Second):
					t.Fatal("no answer")
					return probed{}
				}
			}
			typed := func(b, want string) {
				_, err := w.Write([]byte(b))
				require.NoError(t, err)
				require.Eventually(t, func() bool { return state().input == want }, 2*time.Second, 5*time.Millisecond, "%q: %+v", b, state())
			}
			typed("show users", "show users")
			_, err := w.Write([]byte(tc.seq))
			require.NoError(t, err)
			time.Sleep(20 * time.Millisecond) // the sequence, then the next key
			typed("Z", tc.want)
			s := state()
			assert.Equal(t, screenHome, s.screen)
			assert.True(t, s.focus, "home's input has the keys")
			assert.False(t, s.scanning, "typing s starts no scan")
		})
	}
}
