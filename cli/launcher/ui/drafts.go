// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"cmp"
	"context"
	"errors"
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
	"go.mondoo.com/cnspec/internal/requirements"
)

// Drafts are policy checks the agent wrote with its draft_check tool. Each was
// linted and tried on the current target. They wait in the dock as one offer.
// Opening it, /save, or the agent's save_policy asks the user to save them, all
// of each check on screen, and only the user's Save writes the file. One
// question covers the checks that passed or failed on the target; a check
// without such a result has its own.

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
}

// review is one round of saving drafts to a file.
type review struct {
	file string
	// open counts the questions not yet answered; saved and dropped are the
	// titles answered so far, told to the agent once all are.
	open           int
	saved, dropped []string
	failed         []string // could not be written; they wait again
}

// savePolicyMsg is the agent asking to save drafts; the UI answers on reply
// once the user is asked.
type savePolicyMsg struct {
	file   string
	titles []string
	reply  chan error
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

// SavePolicy asks the user to save drafts to a policy file.
func (h *host) SavePolicy(ctx context.Context, file string, titles []string) error {
	err, failed := request(ctx, h, "save a policy", 5*time.Second,
		func(reply chan error) tea.Msg { return savePolicyMsg{file: file, titles: titles, reply: reply} })
	return cmp.Or(failed, err)
}

// addDraft offers a draft for review. One with the title of a waiting draft
// replaces it: the agent corrected it.
func (m *model) addDraft(d draft) {
	s := &m.agent.drafts
	s.waiting = slices.DeleteFunc(s.waiting, func(o draft) bool { return o.Title == d.Title })
	s.waiting = append(s.waiting, d)
	m.agent.host.list.Draft(d.Title, d.Requirements)
	m.offerDrafts()
}

func (m *model) offerDrafts() {
	label := "Review the check the agent wrote"
	if n := len(m.agent.drafts.waiting); n > 1 {
		label = fmt.Sprintf("Review the %d checks the agent wrote", n)
	}
	m.agent.offer(offer{kind: "draft", label: label, open: func(m *model) tea.Cmd { m.reviewDrafts(""); return nil }})
}

// reviewDrafts asks about the waiting drafts, to save them to file.
func (m *model) reviewDrafts(file string) {
	file, err := draftsPath(file)
	if err == nil {
		err = m.askSave(file, nil)
	}
	if err != nil {
		m.note(visible(err.Error()))
	}
}

// savePolicy is reviewDrafts for the agent, which gets the error. The agent
// may name the file, but only one that is a policy by its name.
func (m *model) savePolicy(name string, titles []string) error {
	file, err := draftsPath(name)
	if err != nil {
		return err
	}
	if !strings.HasSuffix(file, ".mql.yaml") {
		return errors.New("a policy file ends in .mql.yaml")
	}
	return m.askSave(file, titles)
}

// askSave asks to save the waiting drafts with these titles, all when empty.
func (m *model) askSave(file string, titles []string) error {
	a := m.agent
	if len(a.drafts.waiting) == 0 {
		return errors.New("no checks to save yet: ask the agent to write one")
	}
	for _, t := range titles {
		if !slices.ContainsFunc(a.drafts.waiting, func(d draft) bool { return d.Title == t }) {
			return fmt.Errorf("no check with the title %q waits to be saved", t)
		}
	}
	where := " (a new file)?"
	if _, err := os.Lstat(file); err == nil {
		where = ", which exists? They are added to it."
	} else if _, err := os.Stat(filepath.Dir(file)); err != nil {
		return fmt.Errorf("the directory %s does not exist", filepath.Base(filepath.Dir(file)))
	}

	var tried, untried, rest []draft
	for _, d := range a.drafts.waiting {
		switch {
		case len(titles) > 0 && !slices.Contains(titles, d.Title):
			rest = append(rest, d)
		case d.run.Result == string(mqlshell.Pass) || d.run.Result == string(mqlshell.Fail):
			tried = append(tried, d)
		default:
			untried = append(untried, d)
		}
	}
	a.drafts.waiting = rest
	a.offers = slicesDeleteKind(a.offers, "draft")
	if len(rest) > 0 {
		m.offerDrafts()
	}
	var groups [][]draft
	if len(tried) > 0 {
		groups = append(groups, tried)
	}
	for _, d := range untried {
		groups = append(groups, []draft{d})
	}
	r := &review{file: file, open: len(groups)}
	for i, g := range groups {
		if i > 0 { // the first question said it, and may have written the file
			where = "?"
		}
		what := "this check"
		if len(g) > 1 {
			what = fmt.Sprintf("these %d checks", len(g))
		}
		a.push(ask{title: "Save " + what + " to " + visible(file) + where, detail: visible(draftsText(g)),
			yes: "Save", no: "Don't save",
			done: func(m *model, yes bool) tea.Cmd { return m.draftsAnswered(r, g, yes) }})
	}
	return nil
}

// draftsText is what the user reads before they save: a list of the checks
// with their results when there are several, then each in full.
func draftsText(g []draft) string {
	var b strings.Builder
	if len(g) > 1 {
		for i, d := range g {
			fmt.Fprintf(&b, "%d. %s: %s\n", i+1, d.Title, d.run.Result)
		}
		b.WriteString("\n")
	}
	for i, d := range g {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(strings.TrimRight(d.Text(), "\n") + "\n" + runText(d.run))
	}
	return b.String()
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

// draftsAnswered saves drafts, or drops them, and after the last question of
// the review tells the agent and offers a scan with the file.
func (m *model) draftsAnswered(r *review, g []draft, yes bool) tea.Cmd {
	a := m.agent
	file := r.file
	r.open--
	var titles []string
	for _, d := range g {
		if yes {
			uid, err := bundle.AppendCheck(file, d.NewCheck())
			if err != nil {
				m.note("could not save " + visible(d.Title) + ": " + visible(err.Error()) + "\n/save file.mql.yaml picks another file")
				r.failed = append(r.failed, d.Title)
				m.addDraft(d)
				continue
			}
			a.host.addSaved(file)
			a.host.list.Save(d.Title, requirements.Check{UID: uid, Policy: filepath.Base(file)})
			r.saved = append(r.saved, d.Title)
		} else {
			r.dropped = append(r.dropped, d.Title)
			// the agent may have written another one with the title since
			if !slices.ContainsFunc(a.drafts.waiting, func(o draft) bool { return o.Title == d.Title }) {
				a.host.list.Drop(d.Title)
			}
		}
		titles = append(titles, visible(d.Title))
	}
	if len(titles) > 0 {
		if yes {
			m.note("saved to " + visible(file) + ": " + strings.Join(titles, "; "))
		} else {
			m.note("not saved: " + strings.Join(titles, "; "))
		}
	}
	if r.open > 0 {
		return nil
	}
	saved, dropped := r.saved, r.dropped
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
	if len(r.failed) > 0 {
		told = append(told, "cnspec could not write to that file, these still wait to be saved: "+strings.Join(r.failed, "; ")+". Ask the user for another file.")
	}
	if c := a.host.list.Counts(); c.Total > 0 {
		told = append(told, c.String()+".")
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
	if ext := filepath.Ext(file); ext != ".yaml" && ext != ".yml" {
		file += ".mql.yaml"
	}
	return fullPath(file)
}

// fullPath is where a file the user or the agent named really is, which is what
// the user is shown.
func fullPath(file string) (string, error) {
	if rest, ok := strings.CutPrefix(file, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		file = filepath.Join(home, rest)
	}
	file, err := filepath.Abs(file)
	if err != nil {
		return "", err
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(file)); err == nil {
		file = filepath.Join(dir, filepath.Base(file))
	}
	return file, nil
}
