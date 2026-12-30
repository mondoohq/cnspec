// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

// keyScreens opens each screen that takes no typing, with the dock left.
var keyScreens = map[screen]func(t *testing.T, m *model){
	screenScan: func(t *testing.T, m *model) { runningScan(t, m, streamV1) },
	screenOutput: func(t *testing.T, m *model) {
		m.openOutput(m.addRun(command{conn: connector(t, "local"), mode: "sbom"}, "openssl 3.0\n"))
	},
}

func keyScreen(t *testing.T, s screen, w, h int) *model {
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	keyScreens[s](t, m)
	require.Equal(t, s, m.screen)
	m.dockFocus = false
	m.View()
	return m
}

// TestKeyScheme presses the unified keys on every screen that takes no
// typing: the letters mean the same everywhere, the old action letters
// are text for the chat, / opens the commands, and the key help says
// "tab next" and never offers q.
func TestKeyScheme(t *testing.T) {
	for s := range keyScreens {
		t.Run(screenNames[s], func(t *testing.T) {
			// the key help
			m := keyScreen(t, s, 140, 45)
			help, _ := footerLine(m.View())
			assert.Contains(t, help, "tab next")
			assert.NotContains(t, help, "q quit")
			assert.NotRegexp(t, `(^|· )[qnxdeoJY] `, help, "no old action letters")

			// letters other than the actions type into the chat
			for _, k := range []string{"q", "n", "x", "d", "e", "o", "w"} {
				m := keyScreen(t, s, 140, 45)
				_, cmd := m.Update(key(k))
				assert.Nil(t, cmd, k)
				assert.Equal(t, s, m.screen, k)
				assert.True(t, m.dockFocus, k)
				assert.Equal(t, k, m.agent.input, k)
			}

			// / opens the commands
			m = keyScreen(t, s, 140, 45)
			m.Update(key("/"))
			assert.True(t, m.menuOpen())

			// the action letters are text here too: a question that
			// starts with s starts no scan
			for _, k := range []string{"s", "m", "a", "r"} {
				m := keyScreen(t, s, 140, 45)
				_, cmd := m.Update(key(k))
				assert.Nil(t, cmd, k)
				assert.Equal(t, k, m.agent.input, k)
				assert.True(t, m.dockFocus, k)
			}

			// ctrl+c stops what runs on the screen; else a second one quits
			m = keyScreen(t, s, 140, 45)
			m.agent.input = ""
			frozen := time.Now()
			m.clock = func() time.Time { return frozen } // a slow machine stays in the window
			_, cmd := m.Update(key("ctrl+c"))
			if cmd == nil && s != screenScan {
				_, cmd = m.Update(key("ctrl+c")) // the first stopped something: an agent starting
			}
			if s == screenScan {
				assert.Nil(t, cmd)
				assert.Equal(t, screenScan, m.screen, "ctrl+c stops the scan, it does not quit")
			} else {
				require.NotNil(t, cmd)
				assert.IsType(t, quitDisarmMsg{}, cmd(), "the first one only asks for a second")
				assert.Contains(t, ansi.Strip(m.View()), "Press ctrl+c again to quit")
				_, cmd = m.Update(key("ctrl+c"))
				require.NotNil(t, cmd)
				assert.IsType(t, tea.QuitMsg{}, cmd())
			}

			// a phone's key help is what a tap can press, without quit
			m = keyScreen(t, s, 49, 45)
			help, _ = footerLine(m.View())
			assert.NotContains(t, help, "quit")
			assert.NotContains(t, help, "↑↓")
		})
	}
}

// TestBindingsInHelp: /help lists every binding, with the screens it is
// for.
func TestBindingsInHelp(t *testing.T) {
	help := ansi.Strip(helpText(false))
	for _, b := range bindings {
		line := "  " + b.key + " · " + b.does
		assert.Contains(t, help, line)
		for _, s := range b.where {
			assert.True(t, strings.Contains(help, screenNames[s]), b.key)
		}
	}
}

// With the details pane open beside the chat and the input focused, every
// letter types: the pane's keys are its own only once it has the focus.
// The cursor, the border and the footer say which part has the keys.
func TestPaneFocusOwnsKeys(t *testing.T) {
	for _, w := range []int{200, 120} {
		m := detailsModel(t, w, 45)
		m.openDetails(mqlStep(m, 1))
		require.True(t, m.paneSplit())
		require.True(t, m.inputFocus())
		for _, text := range []string{"which", "csv", "sort a", "/help", "rav"} {
			m.agent.setInput(nil, 0)
			typeText(m, text)
			assert.Equal(t, text, m.agent.input, "%d: the input gets every letter", w)
			assert.Equal(t, -1, m.details.sortCol, "nothing sorted")
			assert.False(t, m.details.raw)
		}
		help, _ := footerLine(m.View())
		assert.NotContains(t, help, "c copy", "the footer is the chat's")
		assert.Contains(t, help, "enter")
		before := len(m.agent.entries)

		m.Update(key("tab"))
		assert.True(t, m.paneFocus, "tab goes to the pane, also with text typed")
		assert.Equal(t, "rav", m.agent.input, "which waits in the input")
		m.agent.setInput(nil, 0)
		assert.False(t, m.inputFocus(), "the input shows no cursor")
		help, _ = footerLine(m.View())
		assert.Contains(t, help, "esc close", "the footer is the pane's")
		var copied string
		m.copyText = func(s string) { copied = s }
		_, cmd := m.Update(key("c"))
		assert.Equal(t, "packages { name }", copied, "c copies once the pane has the keys")
		assert.Empty(t, m.agent.input)
		help, _ = footerLine(m.View())
		assert.Contains(t, help, "copied the MQL", "a note in the footer")
		assert.Len(t, m.agent.entries, before, "not in the transcript")
		require.NotNil(t, cmd)
		m.Update(cmd())
		help, _ = footerLine(m.View())
		assert.NotContains(t, help, "copied", "it goes after a moment")
		m.Update(key("s"))
		assert.Equal(t, 0, m.details.sortCol)

		m.Update(key("tab"))
		assert.True(t, m.inputFocus())
		typeText(m, "c")
		assert.Equal(t, "c", m.agent.input)
	}
}

// Where the input does not take the keys, it shows no cursor: the target
// menu has them, and there no letter starts anything or reaches the input.
// On the results with the dock focused, letters type.
func TestLetterKeysNextToInput(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	for _, w := range []int{200, 49} {
		m := detailsModel(t, w, 45)
		m.openConnMenu()
		assert.False(t, m.inputFocus(), "%d: the menu has the keys, no cursor below it", w)
		for _, letter := range []string{"s", "m"} {
			m.Update(key(letter))
		}
		assert.Empty(t, m.agent.input, "%d: letters do not reach the input", w)
		assert.Equal(t, screenConn, m.screen, "%d: and start nothing: the menu stays, no scan from a stray s", w)
		m.closeConnMenu()
		assert.True(t, m.inputFocus(), "%d: back home, the input has them", w)

		m.showResults(coll)
		m.View()
		assert.False(t, m.inputFocus(), "%d: the results have the keys", w)
		if m.paneSplit() {
			m.Update(key("tab"))
		} else {
			m.Update(key("esc")) // the pane covers the screen: back to the chat
		}
		require.True(t, m.inputFocus(), "%d: tab, or esc on a phone, reaches the input", w)
		typeText(m, "scan")
		assert.Equal(t, "scan", m.agent.input, "%d: on the results, the focused input gets every letter", w)
	}
}

// With the details pane focused, its letters are its own (s sorts, a asks
// about the step, r runs it again), esc closes it and ctrl+c still steps
// through the ladder.
func TestDetailsKeyScheme(t *testing.T) {
	for _, size := range [][2]int{{200, 50}, {49, 45}} {
		m := detailsModel(t, size[0], size[1])
		m.openDetails(mqlStep(m, 1))
		m.View()
		m.Update(key("tab")) // beside the chat, the pane takes the keys after tab
		m.Update(key("s"))
		assert.Equal(t, 0, m.details.sortCol, "s sorts, it does not scan")
		assert.NotEqual(t, screenScan, m.screen)
		help, _ := footerLine(m.View())
		if size[0] >= detailsMinWidth {
			assert.Contains(t, help, "esc close")
		}
		frozen := time.Now()
		m.clock = func() time.Time { return frozen }
		_, cmd := m.Update(key("ctrl+c"))
		require.NotNil(t, cmd)
		assert.IsType(t, quitDisarmMsg{}, cmd(), "ctrl+c is the ladder's, also in the pane")
		m.Update(key("esc"))
		assert.Nil(t, m.details)
	}
}
