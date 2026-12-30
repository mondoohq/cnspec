// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"go.mondoo.com/cnspec"
)

// The logo shows while This computer connects: at least splashMin, then
// until the connection is ready, at most splashCap. A key, a tap or a
// resize skips it at once; the connection goes on in the background, and
// the chip says how it is.
const (
	splashMin = 1300 * time.Millisecond
	splashCap = 3 * time.Second
)

type (
	splashDoneMsg struct{} // the cap
	splashMinMsg  struct{} // the least time passed
)

// showSplash reports whether to open with the logo: only on a terminal, and
// not when going straight to a report.
func showSplash(opts Options, tty bool) bool {
	return tty && opts.Report == ""
}

func splashTimer() tea.Cmd {
	return tea.Batch(
		tea.Tick(splashMin, func(time.Time) tea.Msg { return splashMinMsg{} }),
		tea.Tick(splashCap, func(time.Time) tea.Msg { return splashDoneMsg{} }))
}

// localConn is This computer's connection, if it is listed.
func (m *model) localConn() *connection {
	for _, c := range m.shell.conns {
		if c.local {
			return c
		}
	}
	return nil
}

// connectLocal starts This computer's connection at launch, as its first
// query would: no agent is involved and nothing needs approving.
func (m *model) connectLocal() tea.Cmd {
	if c := m.localConn(); c != nil {
		return m.connectConn(c)
	}
	return nil
}

// splashSettled ends the logo once the least time passed and This
// computer is ready, or failed: the chip shows why.
func (m *model) splashSettled() {
	c := m.localConn()
	if m.splash && m.splashMinDone && (c == nil || !c.connecting) {
		m.splash = false
	}
}

// splashStatus is the line under the logo while it loads.
func (m *model) splashStatus() string {
	c := m.localConn()
	switch {
	case c == nil:
		return ""
	case c.connecting:
		return "connecting to " + localLabel + "…"
	case c.err != "":
		return "could not connect to " + localLabel
	case c.session != nil:
		return "ready"
	}
	return ""
}

func version() string {
	v := cnspec.GetVersion()
	if v != "unstable" && !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	return v
}

// splashView is the logo, centered, the version and status under it.
func splashView(width, height int, status string) string {
	logo := styleTitle.Render(cnspec.Logo)
	if width > 0 && (width < lipgloss.Width(logo)+2 || height < lipgloss.Height(logo)+4) {
		logo = styleBadge.Render("cnspec") // too small for the wordmark
	}
	body := lipgloss.JoinVertical(lipgloss.Center, logo, "", styleDim.Render("cnspec "+version()), styleFaint.Render(status))
	if width <= 0 || height <= 0 {
		return body
	}
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, body)
}
