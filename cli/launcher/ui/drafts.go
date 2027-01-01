// Copyright Mondoo, Inc. 2024, 2027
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
// linted and tried on the current target. They wait in the draft of the policy
// (policydraft.go), with an offer in the dock. Opening it, /save, or the agent's
// save_policy asks the user to save the policy, and only the user's Save writes
// the file. The answer no keeps the draft.

// draftsFile is where checks are saved, in the current directory, unless the
// user picks a file.
const draftsFile = "cnspec-checks.mql.yaml"

// draft is a check that waits for the user's review.
type draft struct {
	checkdraft.Draft
	run agent.DraftRun
	id  int // a corrected one gets a new id
}

// tried tells whether it passed or failed on a target.
func (d draft) tried() bool {
	return d.run.Result == string(mqlshell.Pass) || d.run.Result == string(mqlshell.Fail)
}

// draftState is the draft of the policy.
type draftState struct {
	round   int // the conversation: its last views are of no use in the next
	lastID  int
	waiting []draft
	// shipped are the texts of the shipped checks in the requirements
	shipped map[requirements.Check]bundle.CopiedCheck
	file    string // where it is saved, unless the user names another file
	// card is the entry of its card, once carded; opened is set once the pane
	// opened by itself.
	card           int
	carded, opened bool
	// planning is set while a view is made, asking while the user is asked;
	// again then says that the draft changed.
	planning, asking, again bool
}

// savePolicyMsg is the agent asking to save the policy; the UI answers on reply
// once the user is asked.
type savePolicyMsg struct {
	req   agent.SaveRequest
	reply chan error
}

// shippedMsg has the texts of shipped checks that cover a requirement.
type shippedMsg struct {
	checks []bundle.CopiedCheck
	reply  chan error
}

// dropMsg takes checks out of the draft.
type dropMsg struct {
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
		r, err := h.run(ctx, queryRequestMsg{mql: d.MQL, check: d.Title})
		var lacks *mqlshell.NotApplicableError
		switch err = cmp.Or(err, r.err); {
		case errors.As(err, &lacks): // as a scan scores it; the check may be right
			run.Result, run.Out = string(mqlshell.Errored), lacks.Error()
		case err != nil:
			return agent.DraftRun{}, fmt.Errorf("the mql does not run: %w", err)
		default:
			run.Result, run.Out = string(r.verdict), r.out
		}
	}
	err, failed := request(ctx, h, "offer checks", 5*time.Second,
		func(reply chan error) tea.Msg { return draftMsg{draft: draft{Draft: d, run: run}, reply: reply} })
	return run, cmp.Or(failed, err)
}

// SavePolicy asks the user to save the policy. cnspec lints all of it first.
func (h *host) SavePolicy(ctx context.Context, req agent.SaveRequest) error {
	err, failed := request(ctx, h, "save a policy", time.Minute,
		func(reply chan error) tea.Msg { return savePolicyMsg{req: req, reply: reply} })
	return cmp.Or(failed, err)
}

// ShippedChecks gives the UI the texts of shipped checks.
func (h *host) ShippedChecks(ctx context.Context, checks []bundle.CopiedCheck) error {
	err, failed := request(ctx, h, "add shipped checks", 5*time.Second,
		func(reply chan error) tea.Msg { return shippedMsg{checks: checks, reply: reply} })
	return cmp.Or(failed, err)
}

// DropDrafts takes checks out of the draft.
func (h *host) DropDrafts(ctx context.Context, titles []string) error {
	err, failed := request(ctx, h, "change the draft", 5*time.Second,
		func(reply chan error) tea.Msg { return dropMsg{titles: titles, reply: reply} })
	return cmp.Or(failed, err)
}

// addDraft adds a check to the draft. One with the title of a waiting check
// replaces it: the agent corrected it.
func (m *model) addDraft(d draft) tea.Cmd {
	s := &m.agent.drafts
	s.lastID++
	d.id = s.lastID
	s.waiting = slices.DeleteFunc(s.waiting, func(o draft) bool { return o.Title == d.Title })
	s.waiting = append(s.waiting, d)
	m.agent.host.list.Draft(d.Title, d.Requirements)
	return m.refreshPolicy()
}

// addShipped keeps the texts of shipped checks; the requirements say which are
// part of the draft. It is also called when they no longer name one.
func (m *model) addShipped(checks []bundle.CopiedCheck) tea.Cmd {
	s := &m.agent.drafts
	if s.shipped == nil {
		s.shipped = map[requirements.Check]bundle.CopiedCheck{}
	}
	for _, c := range checks {
		s.shipped[requirements.Check{UID: c.UID, Policy: c.Policy}] = c
	}
	if len(checks) == 0 && !s.carded {
		return nil
	}
	return m.refreshPolicy()
}

// dropDrafts takes the checks with these titles out of the draft.
func (m *model) dropDrafts(titles []string) (tea.Cmd, error) {
	s := &m.agent.drafts
	if s.asking {
		return nil, errAsking
	}
	for _, t := range titles {
		if _, err := s.find(t); err != nil {
			return nil, err
		}
	}
	s.waiting = slices.DeleteFunc(s.waiting, func(d draft) bool { return slices.Contains(titles, d.Title) })
	for _, t := range titles {
		m.agent.host.list.Drop(t)
	}
	return m.refreshPolicy(), nil
}

var errAsking = errors.New("the user is asked to save the policy: wait for the answer")

// find is the waiting draft with this title.
func (s *draftState) find(title string) (draft, error) {
	i := slices.IndexFunc(s.waiting, func(d draft) bool { return d.Title == title })
	if i < 0 {
		return draft{}, fmt.Errorf("the draft has no check with the title %q", title)
	}
	return s.waiting[i], nil
}

func (m *model) offerDrafts(v *policyView) {
	label := "Review and save the policy"
	if v.plan != nil {
		label += ": " + v.checksText()
	}
	m.agent.offer(offer{kind: "draft", label: label, open: func(m *model) tea.Cmd { return m.reviewDrafts("") }})
}

// reviewDrafts asks the user to save the policy to file.
func (m *model) reviewDrafts(file string) tea.Cmd {
	return m.savePolicy(agent.SaveRequest{File: file}, false, func(err error) {
		if err != nil {
			m.note(visible(err.Error()))
		}
	})
}

// savePolicy asks to save the policy; reply hears why it cannot, or nil once
// the user is asked. The agent may name the file, but only one that is a policy
// by its name.
func (m *model) savePolicy(req agent.SaveRequest, byAgent bool, reply func(error)) tea.Cmd {
	s := &m.agent.drafts
	draft, err := m.saveRequest(req, byAgent)
	if err != nil {
		reply(err)
		if len(s.waiting) > 0 {
			return m.refreshPolicy() // the offer that was taken comes back
		}
		return nil
	}
	h, round := m.agent.host, s.round
	return func() tea.Msg { return policyAskMsg{policyMsg{round, makePolicy(h.Schema(), draft)}, reply} }
}

func (m *model) saveRequest(req agent.SaveRequest, byAgent bool) (policyRequest, error) {
	s := &m.agent.drafts
	out := m.draftRequest()
	if s.asking {
		return out, errAsking
	}
	file, err := draftsPath(cmp.Or(strings.TrimSpace(req.File), s.file))
	if err != nil {
		return out, err
	}
	out.file = file
	if byAgent && !strings.HasSuffix(file, ".mql.yaml") {
		return out, errors.New("a policy file ends in .mql.yaml")
	}
	if len(req.Titles)+len(req.Copies) > 0 {
		all := out.copies
		out.drafts, out.copies = nil, nil
		for _, t := range req.Titles {
			d, err := s.find(t)
			if err != nil {
				return out, err
			}
			if !slices.ContainsFunc(out.drafts, func(o draft) bool { return o.id == d.id }) {
				out.drafts = append(out.drafts, d)
			}
		}
		for _, c := range req.Copies {
			from := requirements.Check{UID: c.UID, Policy: c.Policy}
			for _, known := range all {
				if known.from == from {
					c.Requirements, c.Impact = known.Requirements, known.Impact
				}
			}
			out.copies = append(out.copies, copied{c, from})
		}
	}
	if len(out.drafts)+len(out.copies) == 0 {
		return out, errors.New("no checks to save yet: ask the agent to write one")
	}
	if _, err := os.Stat(filepath.Dir(file)); err != nil {
		return out, fmt.Errorf("the directory %s does not exist", filepath.Base(filepath.Dir(file)))
	}
	return out, nil
}

// askSave asks the user to save the view, unless saving would add an error to
// the policy: the agent has to fix it first.
func (m *model) askSave(msg policyAskMsg) tea.Cmd {
	a := m.agent
	s := &a.drafts
	v := msg.view
	err := v.err
	switch {
	case msg.round != s.round:
		err = errors.New("the conversation ended")
	case s.asking:
		err = errAsking
	case err == nil && v.errs > 0:
		err = fmt.Errorf("not asked: cnspec policy lint finds errors in %s: %s", filepath.Base(v.file), strings.Join(v.lint[:v.errs], "; "))
	case err == nil && slices.ContainsFunc(v.drafts, func(d draft) bool {
		return !slices.ContainsFunc(s.waiting, func(o draft) bool { return o.id == d.id })
	}):
		err = errors.New("a check changed in the meantime: ask again")
	}
	msg.reply(err)
	if err != nil {
		return m.refreshPolicy()
	}
	a.offers = slicesDeleteKind(a.offers, "draft")
	s.asking = true
	m.showPolicy(v)
	where := " (a new file)?"
	if v.plan.Before != nil {
		where = ", which exists? The checks are added to it."
	}
	a.push(ask{title: "Save the policy to " + visible(v.file) + where, detail: v.question(), yes: "Save", no: "Not now", policy: true,
		done: func(m *model, yes bool) tea.Cmd { return m.saveAnswered(msg.policyMsg, yes) }})
	if m.details == nil { // beside the question, where there is room
		if m.details = m.policyPane(); !m.paneSplit() {
			m.details = nil
		}
	}
	return nil
}

// saveAnswered writes the view the user saw, tells the agent, and offers a scan
// with the file. With no, the draft stays as it is.
func (m *model) saveAnswered(msg policyMsg, yes bool) tea.Cmd {
	a := m.agent
	s := &a.drafts
	v := msg.view
	if msg.round != s.round {
		return nil // the conversation ended with the question open
	}
	s.asking = false
	list := &a.host.list
	var told string
	switch {
	case !yes:
		m.note("not saved: the checks stay in the draft, /save asks again")
		told = "The user did not save the policy. The draft is as it was: ask what to change. draft_check with the same title replaces a check, save_policy with drop removes one."
	default:
		if err := v.plan.Write(); err != nil {
			m.note("could not save the policy: " + visible(err.Error()) + "\n/save asks again, /save file.mql.yaml picks another file")
			told = "cnspec could not write the policy: " + err.Error() + ". Nothing is saved. Ask the user for another file, or to try again."
			break
		}
		file := filepath.Base(v.file)
		s.waiting = slices.DeleteFunc(s.waiting, func(d draft) bool {
			return slices.ContainsFunc(v.drafts, func(o draft) bool { return o.id == d.id })
		})
		for i, d := range v.drafts {
			list.Save(d.Title, requirements.Check{UID: v.plan.Checks[i], Policy: file}, d.tried())
		}
		for _, d := range s.waiting { // corrected while the user was asked
			list.Draft(d.Title, d.Requirements)
		}
		for i, c := range v.copies {
			list.SaveCopy(c.from, requirements.Check{UID: v.plan.Copies[i], Policy: file})
		}
		a.host.addSaved(v.file, v.plan.Policy)
		saved := *v
		saved.saved = true
		m.showPolicy(&saved)
		s.carded = false // what comes next is another draft
		s.file = v.file
		told = fmt.Sprintf("The user saved the policy %s: %s. cnspec offers them a scan with it; scan's policies takes the uid too.",
			v.plan.Policy, v.checksText())
		if m.shell.active != nil {
			a.offer(offer{kind: "saved", label: "Scan " + m.targetName() + " with " + visible(file),
				open: func(m *model) tea.Cmd { return m.scanWith(v.file) }})
		}
	}
	if c := list.Counts(); c.Total > 0 {
		told += " " + c.String() + "."
	}
	return tea.Batch(m.refreshPolicy(), a.notify(told))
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
