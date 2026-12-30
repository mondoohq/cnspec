// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"go.mondoo.com/cnspec/cli/launcher/agent"
)

// readFileMsg is the agent asking to read a file; the UI answers on reply once
// the user has decided.
type readFileMsg struct {
	file  agent.FileRef
	reply chan error
}

// AllowRead asks the user whether the agent may read a file. They can take a
// while to answer.
func (h *host) AllowRead(ctx context.Context, f agent.FileRef) error {
	err, failed := request(ctx, h, "read a file", 10*time.Minute,
		func(reply chan error) tea.Msg { return readFileMsg{file: f, reply: reply} })
	return cmp.Or(failed, err)
}

// errReadDenied is what the agent hears when the user does not let it read.
var errReadDenied = errors.New("the user did not allow it to be read: go on without it, or ask what they want instead")

// allowRead asks about a file once per conversation, by its real path.
func (m *model) allowRead(msg readFileMsg) {
	a := m.agent
	if slices.Contains(a.readable, msg.file.Path) {
		msg.reply <- nil
		return
	}
	path := visible(msg.file.Path)
	a.push(ask{
		title:  fmt.Sprintf("Let the agent read %s (%s)?", path, fileSize(msg.file.Size)),
		detail: "Its text goes to " + a.current().Name + " and its model.",
		yes:    "Read", no: "Don't read", agent: true,
		done: func(m *model, yes bool) tea.Cmd {
			if !yes {
				m.note("not read: " + path)
				msg.reply <- errReadDenied
				return nil
			}
			a.readable = append(a.readable, msg.file.Path)
			m.note("the agent may read " + path + " in this conversation")
			msg.reply <- nil
			return nil
		}})
}

func fileSize(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d bytes", n)
	case n < 1<<20:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}
