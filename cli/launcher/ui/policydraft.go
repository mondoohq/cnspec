// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"cmp"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	acp "github.com/coder/acp-go-sdk"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
	"go.mondoo.com/cnspec/internal/bundle"
	"go.mondoo.com/cnspec/internal/checkdraft"
	"go.mondoo.com/cnspec/internal/requirements"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
)

// The draft of the policy is the file as Save would write it: the checks the
// agent wrote and copies of the shipped ones that cover a requirement, added to
// what the file has. cnspec makes it anew after each check, away from the UI
// goroutine, and lints it. The chat has one card with its summary, and the
// details pane shows the file. What the user is asked to save is the view on
// screen, and only its bytes are written.

// copied is a shipped check for the policy.
type copied struct {
	bundle.CopiedCheck
	from requirements.Check
}

// policyRequest is what a view is made of.
type policyRequest struct {
	file   string
	drafts []draft
	copies []copied
}

// policyView is a policy file as it would be, or was, saved. It is not changed
// once it is shown.
type policyView struct {
	policyRequest
	plan *bundle.Plan
	err  error // why there is no plan
	// lint are the problems that saving adds, those of the level error first;
	// errs counts these. old counts the problems the file has already.
	lint      []string
	errs, old int
	// commands are the titles of the checks saving adds that run commands, in
	// their MQL or a filter; unread are those it cannot tell about
	commands, unread []string
	// lost are the comments of the file that the formatter does not keep
	lost []string
	// had is how many checks the file has, added how many copies are new in it
	had, added int
	saved      bool

	text  string
	lines []styledLine
	fresh map[int]bool // the lines Save adds to a file that exists
	at    int          // the line of the newest check
}

type (
	// policyMsg is a new view of the draft.
	policyMsg struct {
		round int
		view  *policyView
	}
	// policyAskMsg is a view to ask the user about.
	policyAskMsg struct {
		policyMsg
		reply func(error)
	}
)

// makePolicy plans and lints the file. It takes a moment for a large one.
func makePolicy(schema resources.ResourcesSchema, req policyRequest) *policyView {
	v := &policyView{policyRequest: req}
	var checks []bundle.NewCheck
	var copies []bundle.CopiedCheck
	for _, d := range req.drafts {
		checks = append(checks, d.NewCheck())
		v.noteCommands(schema, d.Title, []bundle.Source{{MQL: d.MQL}, {MQL: d.Filter}})
	}
	for _, c := range req.copies {
		copies = append(copies, c.CopiedCheck)
	}
	if v.plan, v.err = bundle.PlanChecks(req.file, checks, copies); v.err != nil {
		return v
	}
	for i, uid := range v.plan.Copies {
		if !slices.Contains(v.plan.Added, uid) {
			continue
		}
		v.added++
		c := copies[i]
		title := cmp.Or(c.Title, c.UID) + " (shipped)"
		if sources, err := c.Sources(); err != nil {
			v.unread = append(v.unread, title)
		} else {
			v.noteCommands(schema, title, sources)
		}
	}

	// the zero options install no provider
	name := filepath.Base(req.file)
	known := map[string]int{}
	if v.plan.Before != nil {
		for _, e := range bundle.LintPolicyBundle(schema, name, v.plan.Before, bundle.LintOptions{}) {
			known[e.RuleID+e.Message]++
			v.old++
		}
		if b, err := bundle.ParseYaml(v.plan.Before); err == nil {
			for _, p := range b.Policies {
				for _, g := range p.Groups {
					v.had += len(g.Checks)
				}
			}
		}
	}
	for _, e := range bundle.LintPolicyBundle(schema, name, v.plan.Data, bundle.LintOptions{}) {
		if known[e.RuleID+e.Message] > 0 {
			known[e.RuleID+e.Message]--
			continue
		}
		msg := visible(strings.Join(strings.Fields(e.Message), " "))
		if len(e.Location) > 0 {
			msg = fmt.Sprintf("line %d: %s", e.Location[0].Line, msg)
		}
		if e.Level == bundle.LevelError {
			v.lint = slices.Insert(v.lint, v.errs, msg)
			v.errs++
		} else {
			v.lint = append(v.lint, msg)
		}
	}

	v.text = visible(string(v.plan.Data))
	v.lines = yamlLines(v.text)
	if v.plan.Before != nil {
		kept := comments(v.lines)
		for _, c := range comments(yamlLines(visible(string(v.plan.Before)))) {
			if i := slices.Index(kept, c); i >= 0 {
				kept = slices.Delete(kept, i, i+1)
			} else {
				v.lost = append(v.lost, c)
			}
		}
		v.fresh = map[int]bool{}
		for _, uid := range v.plan.Added {
			from, to := v.block(uid)
			for i := from; i < to; i++ {
				v.fresh[i] = true
			}
		}
	}
	return v
}

// noteCommands notes a check that runs commands, or that does not compile here,
// for example since its provider is not installed.
func (v *policyView) noteCommands(schema resources.ResourcesSchema, title string, sources []bundle.Source) {
	unread := false
	for _, s := range sources {
		code, err := checkdraft.Compile(schema, s)
		if err != nil {
			unread = true
		} else if len(mqlshell.Uses(code, schema, mqlshell.Approval)) > 0 {
			v.commands = append(v.commands, title)
			return
		}
	}
	if unread {
		v.unread = append(v.unread, title)
	}
}

var uidLine = regexp.MustCompile(`^( *)- uid: "?([^" ]+)"?$`)

// block is where the query with this uid is in the text, by line.
func (v *policyView) block(uid string) (from, to int) {
	indent := -1
	for i, l := range v.lines {
		s := string(l.text)
		if indent >= 0 {
			if t := strings.TrimLeft(s, " "); t != "" && len(s)-len(t) <= indent {
				return from, i
			}
			continue
		}
		// a reference to a variant has the same first line, and nothing else
		if m := uidLine.FindStringSubmatch(s); m != nil && m[2] == uid && i+1 < len(v.lines) &&
			strings.HasPrefix(string(v.lines[i+1].text), m[1]+"  ") {
			from, indent = i, len(m[1])
		}
	}
	if indent < 0 {
		return 0, 0
	}
	return from, len(v.lines)
}

// newest sets the line of the check that is new since the last view.
func (v *policyView) newest(last *policyView) {
	if v.plan == nil || len(v.plan.Added) == 0 {
		return
	}
	uid := v.plan.Added[0]
	if last != nil && last.plan != nil {
		if n := len(v.plan.Checks); n > 0 {
			uid = v.plan.Checks[n-1] // a corrected check is the last one
		}
		for _, u := range v.plan.Added {
			if !slices.Contains(last.plan.Added, u) {
				uid = u
				break
			}
		}
	}
	v.at, _ = v.block(uid)
}

// untried are the titles of the new checks without a pass or a fail.
func (v *policyView) untried() []string {
	var out []string
	for _, d := range v.drafts {
		if !d.tried() {
			out = append(out, d.Title)
		}
	}
	return out
}

func countOf(n int, what string) string { return fmt.Sprintf("%d %s", n, plural(n, what, what+"s")) }

// checksText says what the policy has.
func (v *policyView) checksText() string {
	var parts []string
	if n := len(v.drafts); n > 0 {
		parts = append(parts, countOf(n, "new check"))
	}
	if v.added > 0 {
		parts = append(parts, countOf(v.added, "shipped check")+", copied")
	}
	if n := len(v.copies) - v.added; n > 0 {
		parts = append(parts, countOf(n, "shipped check")+" it has already")
	}
	out := strings.Join(parts, " · ")
	if v.had > 0 {
		out += " · added to the " + countOf(v.had, "check") + " in the file"
	}
	return out
}

// runsText says how the new checks did where they were tried.
func (v *policyView) runsText() string {
	if len(v.drafts) == 0 {
		return ""
	}
	var pass, fail int
	var targets []string
	for _, d := range v.drafts {
		switch d.run.Result {
		case string(mqlshell.Pass):
			pass++
		case string(mqlshell.Fail):
			fail++
		}
		if !slices.Contains(targets, d.run.Target) {
			targets = append(targets, d.run.Target)
		}
	}
	on := "New checks where they were tried"
	if len(targets) == 1 {
		on = "New checks on " + visible(targets[0])
	}
	out := fmt.Sprintf("%s: %d pass, %d fail", on, pass, fail)
	if n := len(v.drafts) - pass - fail; n > 0 {
		out += fmt.Sprintf(", %d without a result", n)
	}
	return out
}

// lintText is the result of cnspec policy lint in a line.
func (v *policyView) lintText() string {
	out := "Lint: no problems"
	switch {
	case v.errs > 0:
		out = "Lint: " + countOf(v.errs, "error")
		if n := len(v.lint) - v.errs; n > 0 {
			out += ", " + countOf(n, "warning")
		}
	case len(v.lint) > 0:
		out = "Lint: " + countOf(len(v.lint), "warning")
	case v.old > 0:
		out = "Lint: no new problems"
	}
	if v.old > 0 {
		out += fmt.Sprintf(" (%d in the file already)", v.old)
	}
	return out
}

func (v *policyView) title() string {
	if v.saved {
		return "Policy saved"
	}
	return "Policy draft"
}

// question is what the user reads before they save: what they cannot see at a
// glance in the file.
func (v *policyView) question() string {
	out := []string{v.checksText()}
	if t := v.runsText(); t != "" {
		out = append(out, t)
	}
	out = append(out, v.lintText())
	list := func(what string, items []string) {
		if len(items) > 0 {
			out = append(out, what)
			for _, t := range items {
				out = append(out, "  - "+visible(t))
			}
		}
	}
	list("Problems:", v.lint)
	list("Comments in the file that saving removes:", v.lost)
	list("Checks that run commands:", v.commands)
	list("Checks that do not compile here, so they may run commands:", v.unread)
	list("New checks without a result, so nobody saw them work:", v.untried())
	return strings.Join(out, "\n")
}

// policyStep draws the policy's card:
//
//	⏺ Policy draft  hardening.mql.yaml
//	  ⎿  30 new checks · 12 shipped checks, copied
//	     New checks on web-1: 25 pass, 5 fail
//	     Lint: no problems · Details ›
func policyStep(v *policyView, n, width int) ([]string, []hit) {
	act := fmt.Sprintf("step:%d", n)
	mark := styleAccent.Render("◌ ")
	if v.saved {
		mark = styleOK.Render("⏺ ")
	}
	out := stepHead(mark, styleStrong.Render(v.title())+"  "+visible(filepath.Base(v.file)), width)
	hits := []hit{{0, 0, ansi.StringWidth(out[0]), act}}
	var body []string
	switch {
	case v.err != nil:
		body = stepText("cnspec cannot add to this file: "+visible(v.err.Error()), width, styleError.Render)
	case v.plan == nil:
		body = stepText("No checks", width, styleDim.Render)
	default:
		body = stepText(v.checksText(), width, styleDim.Render)
		if t := v.runsText(); t != "" {
			body = append(body, stepText(t, width, styleDim.Render)...)
		}
		st := styleDim
		if v.errs > 0 {
			st = styleError
		} else if len(v.lint) > 0 {
			st = styleWarn
		}
		body = append(body, stepText(v.lintText(), width, st.Render)...)
	}
	const link, sep = "Details ›", " · "
	last := len(body) - 1
	if ansi.StringWidth(body[last])+ansi.StringWidth(sep+link) > stepBodyWidth(width) {
		body, last = append(body, ""), last+1
	} else {
		body[last] += styleDim.Render(sep)
	}
	x := stepBodyAt + ansi.StringWidth(body[last])
	body[last] += styleAccent.Render(link)
	hits = append(hits, hit{len(out) + last, x, x + ansi.StringWidth(link), act})
	return append(out, stepBody(body)...), hits
}

// buildPolicy lays out the file for the pane, with a + at what Save adds to a
// file that exists.
func (p *detailPane) buildPolicy(v *policyView, w int, add func(string, int)) {
	at := 0
	mark := v.fresh != nil && !v.saved
	for i, l := range v.lines {
		if i == v.at {
			at = len(p.body)
		}
		if !p.match(string(l.text)) {
			continue
		}
		lead := ""
		if mark {
			if lead = "  "; v.fresh[i] {
				lead = styleOK.Render("+ ")
			}
		}
		for _, row := range l.wrap(max(w-ansi.StringWidth(lead), 8)) {
			add(lead+row, -1)
		}
	}
	// follow the agent's work, until the user moves in the file
	if p.pol != nil && p.pol != v && !p.moved && !v.saved && p.filter == "" {
		p.cur, p.top = at, at
	}
	p.pol = v
}

// policyMeta are the pane's lines over the file.
func (v *policyView) policyMeta() []string {
	if v.plan == nil {
		return nil
	}
	out := []string{styleDim.Render(v.checksText())}
	if t := v.runsText(); t != "" {
		out = append(out, styleDim.Render(t))
	}
	switch {
	case len(v.lint) == 0:
		return append(out, styleOK.Render("✓ ")+styleDim.Render(v.lintText()))
	case v.errs > 0:
		out = append(out, styleError.Render(v.lintText()))
	default:
		out = append(out, styleWarn.Render(v.lintText()))
	}
	for i, l := range v.lint {
		if i == 3 {
			return append(out, styleDim.Render(fmt.Sprintf("  … %d more", len(v.lint)-i)))
		}
		out = append(out, "  "+l)
	}
	return out
}

// draftRequest is all there is to save: the waiting drafts, and the shipped
// checks that cover requirements and are in no file yet.
func (m *model) draftRequest() policyRequest {
	s := &m.agent.drafts
	return policyRequest{file: s.file, drafts: slices.Clone(s.waiting), copies: m.shippedCopies()}
}

func (m *model) shippedCopies() []copied {
	s := &m.agent.drafts
	var out []copied
	for _, c := range m.agent.host.list.ShippedChecks() {
		if text, ok := s.shipped[c.Check]; ok {
			text.Requirements, text.Impact = c.IDs, c.Impact
			out = append(out, copied{text, c.Check})
		}
	}
	return out
}

// refreshPolicy makes the draft's view anew, one at a time.
func (m *model) refreshPolicy() tea.Cmd {
	s := &m.agent.drafts
	if s.planning || s.asking {
		s.again = true
		return nil
	}
	s.again = false
	if s.file == "" {
		file, err := draftsPath("")
		if err != nil {
			m.note(visible(err.Error()))
			return nil
		}
		s.file = file
	}
	req := m.draftRequest()
	if len(req.drafts)+len(req.copies) == 0 {
		m.agent.offers = slicesDeleteKind(m.agent.offers, "draft")
		if s.carded { // the last check was dropped
			m.showPolicy(&policyView{policyRequest: req})
		}
		return nil
	}
	s.planning = true
	h, round := m.agent.host, s.round
	return func() tea.Msg { return policyMsg{round, makePolicy(h.Schema(), req)} }
}

// policyMade takes a new view.
func (m *model) policyMade(msg policyMsg) tea.Cmd {
	s := &m.agent.drafts
	if msg.round != s.round {
		return nil // of a conversation that ended
	}
	s.planning = false
	if s.asking {
		s.again = true // the user decides about the view on screen
		return nil
	}
	m.showPolicy(msg.view)
	m.offerDrafts(msg.view)
	if s.again {
		return m.refreshPolicy()
	}
	return nil
}

// showPolicy puts a view in the draft's card, which the chat gets with the
// first one. The pane opens at it once, and only beside the chat where no other
// one is: the agent's work never covers the user's.
func (m *model) showPolicy(v *policyView) {
	a := m.agent
	s := &a.drafts
	status := acp.ToolCallStatusInProgress
	if v.saved {
		status = acp.ToolCallStatusCompleted
	}
	if e := a.entry(s.card); s.carded && e != nil && e.kind == chatPolicy {
		if v.at == 0 {
			v.newest(e.pol)
		}
		e.pol, e.text, e.status = v, visible(v.file), status
		return
	}
	v.newest(nil)
	old := s.card
	s.card, s.carded = a.base+len(a.entries), true
	a.entries = append(a.entries, chatEntry{kind: chatPolicy, text: visible(v.file), pol: v, status: status})
	switch {
	case m.details != nil && s.opened && m.details.entry == old:
		m.details.entry = s.card // the pane stays with the policy
	case m.details == nil && !s.opened && m.screen == screenHome:
		m.details = m.policyPane()
		m.details.pol = &policyView{} // so that it shows the first check already
		if s.opened = m.paneSplit(); !s.opened {
			m.details = nil
		}
	}
}

func (m *model) policyPane() *detailPane {
	return &detailPane{entry: m.agent.drafts.card, sortCol: -1}
}

// showsPolicy tells whether the pane with the draft is on screen.
func (m *model) showsPolicy() bool {
	return m.paneShown() && m.details.entry == m.agent.drafts.card
}

// viewPolicy opens the pane at the draft, for the user who is asked about it:
// beside the chat, or over it until they come back.
func (m *model) viewPolicy(k *ask) {
	if m.details == nil || m.details.entry != m.agent.drafts.card {
		m.details = m.policyPane()
	}
	k.show = !m.paneSplit()
}
