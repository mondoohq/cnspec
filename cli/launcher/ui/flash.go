// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// flashFor is how long the footer shows a confirmation.
const flashFor = 2 * time.Second

// flashDoneMsg ends confirmation n.
type flashDoneMsg int

// flashNote shows a confirmation in the footer for a moment, instead of a
// line in the transcript.
func (m *model) flashNote(text string) tea.Cmd {
	m.flashes++
	m.flash = text
	n := m.flashes
	return tea.Tick(flashFor, func(time.Time) tea.Msg { return flashDoneMsg(n) })
}
