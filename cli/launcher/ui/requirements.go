// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/internal/requirements"
)

// coverageFile is where the coverage of the requirements is saved, in the
// current directory, unless the user picks a file.
const coverageFile = "requirements-coverage.csv"

// saveCoverageMsg is the agent asking to save the coverage; the UI answers on
// reply once the user is asked.
type saveCoverageMsg struct {
	file  string
	reply chan error
}

// Requirements is the list of the conversation.
func (h *host) Requirements() *requirements.List { return &h.list }

// SaveCoverage asks the user to save the coverage.
func (h *host) SaveCoverage(ctx context.Context, file string) error {
	err, failed := request(ctx, h, "save the coverage", 5*time.Second,
		func(reply chan error) tea.Msg { return saveCoverageMsg{file: file, reply: reply} })
	return cmp.Or(failed, err)
}

// askUserMsg is a question of the agent about requirements; the UI answers on
// reply once the user is asked.
type askUserMsg struct {
	q     agent.Question
	reply chan error
}

// AskUser asks the user about requirements.
func (h *host) AskUser(ctx context.Context, q agent.Question) error {
	err, failed := request(ctx, h, "ask the user", 5*time.Second,
		func(reply chan error) tea.Msg { return askUserMsg{q: q, reply: reply} })
	return cmp.Or(failed, err)
}

// askUser asks the agent's question. The requirements in it are the text of the
// user's file, so that the user decides on that and not on what the agent makes
// of it.
func (m *model) askUser(q agent.Question) {
	round := m.agent.drafts.round
	list := m.agent.host.Requirements()
	var detail []string
	for _, it := range q.About {
		detail = append(detail, visible(it.ID+": "+it.Text))
	}
	if len(detail) > 0 {
		detail = append(detail, "")
	}
	detail = append(detail, visible(q.Text), "", "Recommended: "+visible(q.Recommend), "",
		"For another answer, leave it open and type yours.")
	title, about := "A question about the requirements", "the question \""+q.Text+"\""
	if len(q.IDs) > 0 {
		title = "A question about " + visible(strings.Join(q.IDs, ", "))
		about = strings.Join(q.IDs, ", ")
	}
	m.agent.push(ask{title: title, detail: strings.Join(detail, "\n"), yes: "Use the recommendation", no: "Leave it open",
		done: func(m *model, yes bool) tea.Cmd {
			if round != m.agent.drafts.round {
				return nil // the conversation ended with the question open
			}
			list.Answered(q.IDs)
			if !yes {
				m.note("left open: " + visible(about))
				return m.agent.notify("The user left " + about + " open. Write no check for it, and do not ask again unless they bring it up.")
			}
			m.note("agreed: " + visible(q.Recommend))
			return m.agent.notify("The user agreed to your recommendation for " + about + ": " + q.Recommend +
				" Write the checks for it now, and name this decision in their desc.")
		}})
}

// requirementsCommand shows the counts, which come from cnspec and not from the
// agent, or saves the coverage to a file.
func (m *model) requirementsCommand(file string) {
	list := m.agent.host.Requirements()
	if list.Counts().Total == 0 {
		m.note("no requirements yet: ask the agent to work through a table, such as requirements.xlsx")
		return
	}
	if strings.TrimSpace(file) == "" {
		m.note(list.Counts().String() + "\n/requirements file.csv saves what covers each")
		return
	}
	m.agent.expanded, m.dockFocus = true, true
	if err := m.saveCoverage(file); err != nil {
		m.note(visible(err.Error()))
	}
}

// saveCoverage asks the user to save the coverage to a file.
func (m *model) saveCoverage(name string) error {
	list := m.agent.host.Requirements()
	if list.Counts().Total == 0 {
		return errors.New("there are no requirements")
	}
	file, err := fullPath(cmp.Or(strings.TrimSpace(name), coverageFile))
	if err != nil {
		return err
	}
	if !strings.EqualFold(filepath.Ext(file), ".csv") {
		return errors.New("the coverage is a CSV file: its name ends in .csv")
	}
	if err := requirements.CanWrite(file); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(file), err)
	}
	m.agent.push(ask{
		title: "Save the coverage of the requirements to " + visible(file) + "?",
		// no counts: earlier questions and the agent change them until the answer
		detail: fmt.Sprintf("One row for each of the %d requirements, with its checks or the reason it has none.", list.Counts().Total),
		yes:    "Save", no: "Don't save",
		done: func(m *model, yes bool) tea.Cmd {
			a := m.agent
			if !yes {
				m.note("not saved: " + visible(file))
				return a.notify("The user did not save the coverage.")
			}
			// as it is now: the agent may have gone on
			if err := list.Write(file); err != nil {
				m.note("could not save " + visible(file) + ": " + visible(err.Error()))
				return a.notify("cnspec could not save the coverage: " + err.Error())
			}
			m.note("saved to " + visible(file))
			return a.notify("The user saved the coverage to " + filepath.Base(file) + ". " + list.Counts().String() + ".")
		}})
	return nil
}
