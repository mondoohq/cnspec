// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/coder/acp-go-sdk"
	"go.mondoo.com/cnspec"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
	"go.mondoo.com/cnspec/internal/checkdraft"
)

// AskOptions run one request non-interactively.
type AskOptions struct {
	Request string
	// Agent is an agent id (claude, codex, gemini, opencode, pi), ollama or
	// ollama:<model>, or llm for the CNSPEC_LLM_* server; empty picks as
	// the UI does.
	Agent string
	// Timeout caps the whole run; 5 minutes when zero.
	Timeout time.Duration
	// Commands is deny (the default) or allow: whether the agent's queries
	// that run commands are declined, as if the user denied them, or run.
	Commands string
	Modes    map[string][]string
	// Mode is auto (the default) or approve: whether the agent's queries
	// that contact the network run, or are declined for want of a user.
	Mode mqlshell.Mode
}

// AskTranscript is what a non-interactive run prints, as JSON.
type AskTranscript struct {
	Version          int        `json:"version"`
	CnspecVersion    string     `json:"cnspec_version"`
	Agent            string     `json:"agent"`
	Model            string     `json:"model"`
	Request          string     `json:"request"`
	Answer           string     `json:"answer"`
	ThoughtsMs       int64      `json:"thoughts_ms"`
	ToolCalls        []AskCall  `json:"tool_calls"`
	ScanOffers       []AskOffer `json:"scan_offers"`
	DeclinedCommands []string   `json:"declined_commands"`
	// DeclinedNetwork are the queries declined only because they contact the
	// network, in approve mode.
	DeclinedNetwork []string `json:"declined_network,omitempty"`
	// CheckDrafts are the policy checks the agent wrote; nothing saves them.
	CheckDrafts []AskDraft `json:"check_drafts,omitempty"`
	Stopped     string     `json:"stopped"`
	Error       string     `json:"error"`
	DurationMs  int64      `json:"duration_ms"`
}

// AskCall is one call of a cnspec tool.
type AskCall struct {
	Tool    string          `json:"tool"`
	Input   json.RawMessage `json:"input"`
	Summary string          `json:"summary"`
	Error   string          `json:"error"`
	Ms      int64           `json:"ms"`
}

// AskOffer is a scan the agent offered; it never runs.
type AskOffer struct {
	Connector string         `json:"connector"`
	Mode      string         `json:"mode"`
	Values    map[string]any `json:"values"`
	Policies  []string       `json:"policies"`
}

// AskDraft is a policy check the agent wrote, and how it did on this computer.
type AskDraft struct {
	checkdraft.Draft
	Run agent.DraftRun `json:"run"`
}

// How a run stopped.
const (
	stopDone      = "done"
	stopToolLimit = "tool_limit"
	stopTimeout   = "timeout"
	stopCancelled = "cancelled"
	stopError     = "error"
)

// askTimeout is the default cap of a run.
const askTimeout = 5 * time.Minute

// Ask runs one request through an agent without a terminal, on This
// computer, and writes the transcript to out as JSON. It returns the exit
// code: 0 when the run finished, 2 when it could not start.
func Ask(ctx context.Context, opts AskOptions, out io.Writer) int {
	found, hints := findAgents()
	self, _ := os.Executable()
	r := newAsker(Catalog(), opts, found, hints, self)
	t := r.run(ctx)
	if err := writeTranscript(out, t); err != nil {
		return 2
	}
	return r.code()
}

// writeTranscript prints a transcript as indented JSON.
func writeTranscript(out io.Writer, t AskTranscript) error {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(t); err != nil {
		return err
	}
	// JSON allows DEL and the C1 control characters as they are, and a
	// terminal acts on them
	var safe strings.Builder
	for _, r := range b.String() {
		if r >= 0x7f && r < 0xa0 {
			fmt.Fprintf(&safe, `\u%04x`, r)
			continue
		}
		safe.WriteRune(r)
	}
	_, err := io.WriteString(out, safe.String())
	return err
}

// code is the exit code: 2 when the run could not start.
func (r *asker) code() int {
	if r.setupFailed {
		return 2
	}
	return 0
}

// asker drives the launcher's model without a screen: the real agent
// session, tools and MQL connection, with nobody at the keys. Messages the
// UI would get arrive on msgs; asks are answered by the options.
type asker struct {
	m     *model
	opts  AskOptions
	f     agent.Found
	err   error // no agent to run
	msgs  chan tea.Msg
	done  chan struct{}
	start time.Time

	mu     sync.Mutex
	calls  []AskCall
	offers []AskOffer

	t           AskTranscript
	answer      strings.Builder
	thinking    time.Time // since when the agent thinks; zero when not
	thoughts    time.Duration
	setupFailed bool
	connected   bool
	closing     bool
}

func newAsker(catalog []forms.Connector, opts AskOptions, found []agent.Found, hints []string, self string) *asker {
	r := &asker{opts: opts, msgs: make(chan tea.Msg, 256), done: make(chan struct{})}
	r.t = AskTranscript{Version: 1, CnspecVersion: cnspec.GetVersion(), Agent: opts.Agent, Request: opts.Request,
		ToolCalls: []AskCall{}, ScanOffers: []AskOffer{}, DeclinedCommands: []string{}}
	m := newModel(catalog, Options{Modes: opts.Modes, Mode: opts.Mode})
	m.width, m.height = 120, 40 // layout code expects a size; nothing is drawn
	r.m = m
	r.f, r.err = pickAgent(found, hints, opts.Agent)
	if strings.TrimSpace(opts.Request) == "" {
		r.err = errors.New("the request is empty")
	}
	if c := opts.Commands; c != "" && c != "deny" && c != "allow" {
		r.err = fmt.Errorf("--commands is deny or allow, not %q", c)
	}
	if self == "" && r.err == nil {
		r.err = errors.New("cannot find the cnspec binary the agent's tools run")
	}
	if r.err == nil {
		r.t.Agent = askID(r.f)
		if r.f.LLM != nil {
			r.t.Model = r.f.LLM.Model
		}
		a := newAgentUI([]agent.Found{r.f}, catalog, self)
		a.wrap = r.record
		m.setAgent(a)
	}
	m.agent.host.send = r.post
	return r
}

// pickAgent finds the agent an id names; empty picks the first found, as
// the UI does.
func pickAgent(found []agent.Found, hints []string, id string) (agent.Found, error) {
	why := func(err error) error {
		if len(hints) > 0 {
			return fmt.Errorf("%w (%s)", err, strings.Join(hints, " "))
		}
		return err
	}
	if id == "" {
		if len(found) == 0 {
			return agent.Found{}, why(errors.New("no agent found"))
		}
		return found[0], nil
	}
	want, model, _ := strings.Cut(id, ":")
	if want == "llm" {
		want = "custom"
	}
	i := slices.IndexFunc(found, func(f agent.Found) bool { return f.ID == want })
	if i < 0 {
		var ids []string
		for _, f := range found {
			ids = append(ids, askID(f))
		}
		if len(ids) == 0 {
			ids = []string{"none"}
		}
		return agent.Found{}, why(fmt.Errorf("agent %q not found; found: %s", id, strings.Join(ids, ", ")))
	}
	f := found[i]
	if model != "" {
		if f.LLM == nil {
			return agent.Found{}, fmt.Errorf("%s takes no model", f.ID)
		}
		l := *f.LLM // the probe's copy stays as it was
		if err := l.SetModel(model); err != nil {
			return agent.Found{}, err
		}
		f.LLM = &l
	}
	return f, nil
}

// askID is the id --with takes for an agent.
func askID(f agent.Found) string {
	if f.ID == "custom" {
		return "llm"
	}
	return f.ID
}

// post takes a message for the model from any goroutine.
func (r *asker) post(msg tea.Msg) {
	select {
	case r.msgs <- msg:
	case <-r.done:
	}
}

// exec runs a command as bubbletea would, and posts its message.
func (r *asker) exec(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		msg := cmd()
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				r.exec(c)
			}
			return
		}
		if msg != nil {
			r.post(msg)
		}
	}()
}

func (r *asker) run(ctx context.Context) AskTranscript {
	r.start = time.Now()
	defer close(r.done)
	defer r.m.closeShell()
	defer r.m.agent.close()
	if r.err != nil {
		return r.fail(r.err)
	}
	timeout := r.opts.Timeout
	if timeout <= 0 {
		timeout = askTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	r.exec(r.m.connectLocal())
	for !r.connected {
		select {
		case msg := <-r.msgs:
			r.handle(msg)
		case <-ctx.Done():
			return r.fail(errors.New("no connection to This computer in time"))
		}
	}
	if c := r.m.localConn(); c == nil || c.session == nil {
		why := "it is off"
		if c != nil && c.err != "" {
			why = c.err
		}
		return r.fail(fmt.Errorf("cannot connect to This computer: %s", why))
	}

	a := r.m.agent
	a.entries = append(a.entries, chatEntry{kind: chatUser, text: r.opts.Request})
	r.exec(a.ask(r.m.withTarget(r.opts.Request)))
	for r.t.Stopped == "" {
		select {
		case msg := <-r.msgs:
			r.handle(msg)
		case <-ctx.Done():
			r.t.Stopped = stopTimeout
			if ctx.Err() == context.Canceled {
				r.t.Stopped = stopCancelled
			}
			if a.stopStart() {
				break
			}
			if s := a.session; s != nil {
				s.Cancel()
			}
		}
	}
	return r.finish()
}

// handle is the UI's Update, with the user's part answered.
func (r *asker) handle(msg tea.Msg) {
	m, a := r.m, r.m.agent
	switch msg := msg.(type) {
	case shellReadyMsg:
		if msg.conn.local {
			defer func() { r.connected = true }()
		}
	case agentReadyMsg:
		if msg.err != nil && !errors.Is(msg.err, context.Canceled) {
			r.setupFailed = true
			r.t.Stopped, r.t.Error = stopError, scrub(msg.err.Error())
		}
	case agentEventMsg:
		if msg.session != a.session {
			return
		}
		switch e := msg.ev.(type) {
		case agent.UpdateEvent:
			r.update(e.Update)
		case agent.PermissionEvent:
			e.Reply <- "" // the agent's own tools: nobody is there to allow them
			r.exec(a.wait())
			return
		case agent.TurnDoneEvent:
			r.think(false)
			switch {
			case e.Err != nil:
				r.t.Error = scrub(e.Err.Error())
				r.t.Stopped = stopError
			case r.t.Stopped != "": // timed out or cancelled meanwhile
			case e.Stop == acp.StopReasonMaxTurnRequests:
				r.t.Stopped = stopToolLimit
			case e.Stop == acp.StopReasonCancelled:
				r.t.Stopped = stopCancelled
			default:
				r.t.Stopped = stopDone
			}
		case agent.ClosedEvent:
			if r.t.Stopped == "" {
				r.t.Stopped = stopError
				r.t.Error = "the agent stopped"
				if e.Err != nil {
					r.t.Error = scrub(e.Err.Error())
				}
			}
		}
	case approveMsg:
		switch commands := len(msg.needs.Commands) > 0; {
		case r.opts.Commands == "allow" && len(msg.needs.Network) == 0:
			msg.q.approved = true
			r.exec(m.runOnly(msg.q, msg.conn))
			return
		case commands && r.opts.Commands != "allow":
			r.t.DeclinedCommands = append(r.t.DeclinedCommands, hideSecrets(msg.q.src))
		default:
			r.t.DeclinedNetwork = append(r.t.DeclinedNetwork, hideSecrets(msg.q.src))
		}
		r.exec(m.queryDone(queryDoneMsg{pendingQuery: msg.q, err: deniedErr(msg.needs)}))
		return
	case agentFormMsg, agentScanMsg:
		return // recorded with the scan call; nobody opens it
	case readFileMsg:
		msg.reply <- errors.New("this run has no user to allow it: answer without the file")
		return
	case askUserMsg:
		msg.reply <- errors.New("this run has no user to ask: put the question and your recommendation in the answer")
		return
	case saveCoverageMsg:
		msg.reply <- errors.New("this run has no user and saves nothing")
		return
	case savePolicyMsg:
		msg.reply <- nil // the tool says that nobody is there
		return
	case shippedMsg:
		msg.reply <- nil // no policy to add them to
		return
	case dropMsg:
		r.t.CheckDrafts = slices.DeleteFunc(r.t.CheckDrafts, func(d AskDraft) bool { return slices.Contains(msg.titles, d.Title) })
		msg.reply <- nil
		return
	case draftMsg:
		r.t.CheckDrafts = append(r.t.CheckDrafts, AskDraft{msg.draft.Draft, msg.draft.run})
		msg.reply <- nil
		return
	case closeRequestMsg:
		r.closing = true
		msg.reply <- nil // the run ends with the turn
		return
	case tea.QuitMsg:
		return
	}
	_, cmd := m.Update(msg)
	r.exec(cmd)
}

// update collects the answer and the time spent thinking.
func (r *asker) update(u acp.SessionUpdate) {
	switch {
	case u.AgentThoughtChunk != nil:
		r.think(true)
	case u.AgentMessageChunk != nil:
		r.think(false)
		if t := u.AgentMessageChunk.Content.Text; t != nil {
			if r.answer.Len()+len(t.Text) > maxStreamed { // the chat cancels the turn
				r.t.Error = "the answer is over 1 MB: it is cut"
				return
			}
			r.answer.WriteString(t.Text)
		}
	default:
		r.think(false)
	}
}

func (r *asker) think(on bool) {
	now := time.Now()
	switch {
	case on && r.thinking.IsZero():
		r.thinking = now
	case !on && !r.thinking.IsZero():
		r.thoughts += now.Sub(r.thinking)
		r.thinking = time.Time{}
	}
}

// fail ends a run that could not start.
func (r *asker) fail(err error) AskTranscript {
	r.setupFailed = true
	r.t.Stopped, r.t.Error = stopError, scrub(err.Error())
	return r.finish()
}

func (r *asker) finish() AskTranscript {
	r.think(false)
	r.mu.Lock()
	r.t.ToolCalls = append(r.t.ToolCalls, r.calls...)
	r.t.ScanOffers = append(r.t.ScanOffers, r.offers...)
	r.mu.Unlock()
	for i := range r.t.ToolCalls {
		if r.t.ToolCalls[i].Input == nil {
			r.t.ToolCalls[i].Input = json.RawMessage("{}")
		}
	}
	r.t.Answer = strings.TrimSpace(r.answer.String())
	r.t.ThoughtsMs = r.thoughts.Milliseconds()
	r.t.DurationMs = time.Since(r.start).Milliseconds()
	return r.t
}

// record wraps the tools to note each call: its input, the query's
// summary line or the error, and how long it took. A scan is noted as an
// offer, and the agent hears it was cancelled.
func (r *asker) record(tools []agent.Tool) []agent.Tool {
	out := slices.Clone(tools)
	for i := range out {
		t := &out[i]
		call := t.Call
		t.Call = func(ctx context.Context, args json.RawMessage) (string, error) {
			r.mu.Lock()
			n := len(r.calls)
			r.calls = append(r.calls, AskCall{Tool: t.Name, Input: callInput(*t, args)})
			r.mu.Unlock()
			start := time.Now()
			res, err := call(ctx, args)
			r.mu.Lock()
			defer r.mu.Unlock()
			c := &r.calls[n]
			c.Ms = time.Since(start).Milliseconds()
			if err != nil {
				c.Error = scrub(err.Error())
				return res, err
			}
			if t.Name == "query" {
				if line, _, ok := strings.Cut(res, "\n"); ok {
					line, _ = strings.CutPrefix(line, "Summary: ")
					c.Summary = untimed(line)
				}
			}
			if t.Unattended == nil {
				return res, nil
			}
			heard := t.Unattended(res)
			if t.Name == "scan" && heard != res {
				r.offers = append(r.offers, scanOffer(args))
			}
			return heard, nil
		}
	}
	return out
}

// untimed drops the time a summary line ends with: ms has it.
func untimed(line string) string {
	if i := strings.LastIndex(line, " · "); i >= 0 {
		if _, err := time.ParseDuration(line[i+len(" · "):]); err == nil {
			return line[:i]
		}
	}
	return line
}

// scanOffer is a scan call that succeeded, as an offer.
func scanOffer(args json.RawMessage) AskOffer {
	var a struct {
		Connector string         `json:"connector"`
		Values    map[string]any `json:"values"`
		Mode      string         `json:"mode"`
		Policies  []string       `json:"policies"`
	}
	_ = json.Unmarshal(args, &a)
	o := AskOffer{Connector: a.Connector, Mode: a.Mode, Values: a.Values, Policies: a.Policies}
	if o.Connector == "" {
		o.Connector = "local" // the current target, This computer
	}
	if o.Mode == "" {
		o.Mode = "scan"
	}
	if o.Values == nil {
		o.Values = map[string]any{}
	}
	if o.Policies == nil {
		o.Policies = []string{}
	}
	return o
}

// callInput is a call's input as the transcript keeps it, without the values
// the tool names as secret.
func callInput(t agent.Tool, args json.RawMessage) json.RawMessage {
	var in map[string]any
	if json.Unmarshal(args, &in) != nil {
		b, _ := json.Marshal(map[string]any{"raw": hideSecrets(string(args))})
		return b
	}
	if t.Redact != nil {
		t.Redact(in)
	}
	b, err := json.Marshal(in)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}
