// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
	"go.mondoo.com/cnspec/internal/bundle"
	"go.mondoo.com/cnspec/internal/checkdraft"
)

// Drafts are policy checks the agent wrote with its draft_check tool. Each was
// linted and tried on the current target. They wait in the dock as one offer;
// opening it, or /save, asks about each check in turn, all of it on screen,
// and only the user's Save writes it. The file is the user's choice too: the
// default below, or the one they give /save. The agent never names it.

// draftsFile is where checks are saved, in the current directory, unless the
// user picks a file.
const draftsFile = "cnspec-checks.mql.yaml"

// draft is a check that waits for the user's review.
type draft struct {
	checkdraft.Draft
	run agent.DraftRun
}

// draftState are the drafts and the review of them.
type draftState struct {
	waiting []draft
	// reviewing counts the asks still open; saved and dropped are the
	// titles answered so far, told to the agent once all are.
	reviewing      int
	saved, dropped []string
}

// draftMsg is a check for the user to review; the UI answers on reply once it
// has it.
type draftMsg struct {
	draft draft
	reply chan error
}

// Draft tries a check on the active target and offers it to the user. The
// filter runs first: where it is false, a scan would not run the check. Both
// are the agent's queries, held to the same rules and approvals.
func (h *host) Draft(ctx context.Context, d checkdraft.Draft) (agent.DraftRun, error) {
	fits, err := h.run(ctx, queryRequestMsg{mql: d.Filter, quiet: true})
	if err = cmp.Or(err, fits.err); err != nil {
		return agent.DraftRun{}, fmt.Errorf("the filter does not run: %w", err)
	}
	run := agent.DraftRun{Target: fits.target}
	if fits.verdict == mqlshell.Pass {
		r, err := h.run(ctx, queryRequestMsg{mql: d.MQL})
		if err = cmp.Or(err, r.err); err != nil {
			return agent.DraftRun{}, fmt.Errorf("the mql does not run: %w", err)
		}
		run.Result, run.Out = string(r.verdict), r.out
	}
	err, failed := request(ctx, h, "offer checks", 5*time.Second,
		func(reply chan error) tea.Msg { return draftMsg{draft: draft{d, run}, reply: reply} })
	return run, cmp.Or(failed, err)
}

// addDraft offers a draft for review. One with the title of a waiting draft
// replaces it: the agent corrected it.
func (m *model) addDraft(d draft) {
	s := &m.agent.drafts
	s.waiting = slices.DeleteFunc(s.waiting, func(o draft) bool { return o.Title == d.Title })
	s.waiting = append(s.waiting, d)
	m.offerDrafts()
}

func (m *model) offerDrafts() {
	label := "Review the check the agent wrote"
	if n := len(m.agent.drafts.waiting); n > 1 {
		label = fmt.Sprintf("Review the %d checks the agent wrote", n)
	}
	m.agent.offer(offer{kind: "draft", label: label, open: func(m *model) tea.Cmd { m.reviewDrafts(""); return nil }})
}

// reviewDrafts asks about each waiting draft, to save it to file.
func (m *model) reviewDrafts(file string) {
	a := m.agent
	if len(a.drafts.waiting) == 0 {
		m.note("no checks to save yet: ask the agent to write one")
		return
	}
	file, err := draftsPath(file)
	if err != nil {
		m.note(err.Error())
		return
	}
	drafts := a.drafts.waiting
	a.drafts.waiting = nil
	a.offers = slicesDeleteKind(a.offers, "draft")
	a.drafts.reviewing += len(drafts)
	for _, d := range drafts {
		a.push(ask{title: "Save this check to " + visible(file) + "?", detail: visible(d.Text() + "\n" + runText(d.run)),
			yes: "Save", no: "Don't save",
			done: func(m *model, yes bool) tea.Cmd { return m.draftAnswered(d, file, yes) }})
	}
}

// runText says how a draft did on the target it was tried on.
func runText(r agent.DraftRun) string {
	switch r.Result {
	case "":
		return "Not tried: it does not apply to " + r.Target
	case string(mqlshell.Pass):
		return "Passes on " + r.Target
	case string(mqlshell.Fail):
		return "Fails on " + r.Target
	case string(mqlshell.Skip):
		return "Skipped on " + r.Target + ": the result is neither true nor false"
	}
	return "On " + r.Target + ": " + r.Result
}

// draftAnswered saves a draft, or drops it, and after the last one tells the
// agent and offers a scan with the file.
func (m *model) draftAnswered(d draft, file string, yes bool) tea.Cmd {
	a := m.agent
	s := &a.drafts
	s.reviewing--
	title := visible(d.Title)
	if yes {
		if _, err := bundle.AppendCheck(file, d.NewCheck()); err != nil {
			m.note("could not save the check: " + visible(err.Error()) + "\n/save file.mql.yaml picks another file")
			m.addDraft(d)
		} else {
			m.note("saved " + title + " to " + visible(file))
			a.host.addSaved(file)
			s.saved = append(s.saved, d.Title)
		}
	} else {
		m.note("not saved: " + title)
		s.dropped = append(s.dropped, d.Title)
	}
	if s.reviewing > 0 {
		return nil
	}
	saved, dropped := s.saved, s.dropped
	s.saved, s.dropped = nil, nil
	var told []string
	if len(saved) > 0 {
		told = append(told, fmt.Sprintf("The user saved to the policy %s: %s. cnspec offers them a scan with it; scan's policies takes the uid too.",
			bundle.PolicyUIDForFile(file), strings.Join(saved, "; ")))
		if m.shell.active != nil {
			a.offer(offer{kind: "saved", label: "Scan " + m.targetName() + " with " + visible(filepath.Base(file)),
				open: func(m *model) tea.Cmd { return m.scanWith(file) }})
		}
	}
	if len(dropped) > 0 {
		told = append(told, "The user did not save: "+strings.Join(dropped, "; ")+". Ask what to change, do not propose the same again.")
	}
	if len(told) == 0 {
		return nil
	}
	return a.notify(strings.Join(told, " "))
}

// scanWith scans the current target with only the policies in file.
func (m *model) scanWith(file string) tea.Cmd {
	c := m.shell.active
	if c == nil {
		m.note("connect a target first: ctrl+k or /connect")
		return nil
	}
	cmd := c.cmd
	cmd.mode, cmd.bundles = "", []string{file}
	m.agentForm = true // the agent hears that it started
	return func() tea.Msg { return startScanMsg{cmd: cmd} }
}

// draftsPath is the full path of the file checks are saved to; a name without
// a YAML ending gets one.
func draftsPath(file string) (string, error) {
	file = cmp.Or(strings.TrimSpace(file), draftsFile)
	if rest, ok := strings.CutPrefix(file, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		file = filepath.Join(home, rest)
	}
	if ext := filepath.Ext(file); ext != ".yaml" && ext != ".yml" {
		file += ".mql.yaml"
	}
	return filepath.Abs(file)
}
