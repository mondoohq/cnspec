// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"errors"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
)

func TestSplash(t *testing.T) {
	assert.False(t, showSplash(Options{}, false), "no logo when not on a terminal")
	assert.False(t, showSplash(Options{Report: "r.json"}, true))
	assert.True(t, showSplash(Options{}, true))

	m := newModel(forms.Catalog(forms.Embedded()), Options{})
	m.splash = true
	require.NotNil(t, m.Init())
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	assert.Contains(t, m.View(), "mondoo")
	m.Update(key("x"))
	assert.False(t, m.splash, "any key skips the logo")
	assert.Equal(t, "", m.start.query, "the key only skips")

	m.splash = true
	m.Update(splashDoneMsg{})
	assert.False(t, m.splash)
	assert.Contains(t, m.View(), "cnspec", "the header keeps the name and version")
}

// fakeLocal makes This computer's connection wait for done, then succeed
// or fail; it reports when it started.
func fakeLocal(t *testing.T, m *model, fail bool) (started *bool, done chan struct{}) {
	t.Helper()
	fakeShell(t, m)
	connect := m.shell.connect
	started, done = new(bool), make(chan struct{})
	m.shell.connect = func(c command) (*mqlshell.Session, error) {
		*started = true
		<-done
		if fail {
			return nil, errors.New("no providers found")
		}
		return connect(c)
	}
	return started, done
}

// The logo shows while This computer connects: it ends at the least time
// when the connection is ready by then, else when it is ready, at most at
// the cap; a key ends it at once. The connection starts at launch.
func TestSplashWhileConnecting(t *testing.T) {
	splashModel := func(t *testing.T, fail bool) (*model, tea.Msg, chan struct{}) {
		m := newModel(forms.Catalog(forms.Embedded()), Options{})
		started, done := fakeLocal(t, m, fail)
		m.splash = true
		cmd := m.Init()
		require.NotNil(t, cmd)
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
		// the connection is one of the commands Init started
		ready := make(chan tea.Msg, 1)
		for _, c := range cmd().(tea.BatchMsg) {
			if c == nil {
				continue
			}
			go func(c tea.Cmd) {
				if msg, ok := c().(shellReadyMsg); ok {
					ready <- msg
				}
			}(c)
		}
		require.Eventually(t, func() bool { return *started }, time.Second, time.Millisecond, "This computer connects at launch")
		assert.Contains(t, ansi.Strip(m.View()), "connecting to This computer…")
		close(done)
		return m, <-ready, done
	}

	// ready early: the logo ends at the least time
	m, ready, _ := splashModel(t, false)
	m.Update(ready)
	assert.True(t, m.splash, "the least time has not passed")
	assert.Contains(t, ansi.Strip(m.View()), "ready")
	m.Update(splashMinMsg{})
	assert.False(t, m.splash)
	assert.Contains(t, ansi.Strip(m.View()), "● This computer")

	// slow: the least time passes, the logo waits, the cap ends it
	m = newModel(forms.Catalog(forms.Embedded()), Options{})
	fakeLocal(t, m, false)
	m.splash = true
	m.Init()
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.Update(splashMinMsg{})
	assert.True(t, m.splash, "still connecting")
	m.Update(splashDoneMsg{})
	assert.False(t, m.splash, "the cap")
	assert.Contains(t, ansi.Strip(m.View()), "◌ This computer", "the chip says it connects")

	// a key skips it at once
	m = newModel(forms.Catalog(forms.Embedded()), Options{})
	fakeLocal(t, m, false)
	m.splash = true
	m.Init()
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.Update(key("x"))
	assert.False(t, m.splash)

	// failure: the logo ends normally, the chip shows ✗, the menu why
	m, ready, _ = splashModel(t, true)
	m.Update(splashMinMsg{})
	m.Update(ready)
	assert.False(t, m.splash)
	assert.Contains(t, ansi.Strip(m.View()), "✗ This computer")
	openMenu(t, m)
	assert.Contains(t, ansi.Strip(m.View()), "no providers found")
}
