// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	acp "github.com/coder/acp-go-sdk"
	"go.mondoo.com/cnspec"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/forms"
)

// The agent: the user's own coding agent, spoken to over ACP, with
// cnspec's tools as its only way to act. One session lives as long as the
// launcher; home is the chat, and the results share it through the chat
// dock at the bottom of the screen (dock.go).

type chatKind int

const (
	chatUser chatKind = iota
	chatAgent
	chatThought
	chatTool
	chatPlan
	chatNote
	chatError
	chatMQL     // a query, the user's or the agent's
	chatResult  // its result
	chatDown    // the agent stopped: Restart · Switch agent · details
	chatSudo    // a query needs root: Reconnect with sudo
	chatAsMQL   // text typed to ask ran as MQL: ask instead
	chatScan    // a scan: live while it runs, then one line (scanlog.go)
	chatConnect // a connection opening, then whether it did
	chatFinding // a check (or results) the agent's show tool put in the chat (finding.go)
)

type chatEntry struct {
	kind   chatKind
	text   string
	id     string // tool call id
	status acp.ToolCallStatus
	// detail is what went wrong, for chatDown, shown after a tap (open).
	detail string
	open   bool
	// byAgent: a query the agent ran; summary follows its "ran" line,
	// e.g. "312 rows".
	byAgent bool
	summary string
	// ref is what the entry points to: a scan's number in the session
	ref int
	// q is a query's run, on its line and its result: what the details
	// pane shows
	q *queryInfo
	// scan is a finished scan's summary and worst checks, for its step
	scan *scanInfo
	// find is what a finding's card shows and its pane opens at
	find *findingInfo
	// sel marks the step selected in the transcript (alt+↑↓)
	sel bool
	// a thought's first and latest chunk, and how many came
	t0, t1 time.Time
	chunks int
}

// noAgentName stands in for the agent's name while there is none.
const noAgentName = "an agent"

// connectText is the agents panel's title without an agent.
const connectText = "Connect an agent to talk to cnspec"

type (
	agentReadyMsg struct {
		session  *agent.Session
		listener *agent.Listener // a new one, for ready to keep
		start    int             // which start this ends
		err      error
	}
	// agentEventMsg is an event of a session; the UI drops those of a
	// session that ended.
	agentEventMsg struct {
		ev      any
		session *agent.Session
	}
)

// agentUI is the agent pane and its session.
type agentUI struct {
	found   []agent.Found
	pick    int
	self    string // the cnspec binary, for the MCP bridge
	catalog []forms.Connector
	host    *host
	open    agent.Opener
	// wrap, when set, wraps the tools a session gets: the non-interactive
	// mode records the calls.
	wrap func([]agent.Tool) []agent.Tool

	listener *agent.Listener
	session  *agent.Session
	starting bool
	cancel   context.CancelFunc // stops a session that is starting
	starts   int                // counts starts, and those given up
	pending  string             // the prompt waiting for the session to start
	// told is the current target as the session last heard it, toldIn
	// that session: a question carries the target when it changed
	told   string
	toldIn *agent.Session
	// llmHints say how to start the model servers that did not answer
	llmHints []string
	// live draws a running scan's entry, outside the cache: only it
	// changes on progress ticks
	live func(e chatEntry, width int) ([]string, []hit)
	busy bool
	// asks wait for the user's answer, the shown one first (asks.go);
	// dropAgent and dropAll ask the model to drop them once a session
	// ends or the conversation starts over.
	asks   []*ask
	offers []offer
	// base counts the entries trimmed from the front: references to
	// entries (queries, taps) are absolute, base plus the index.
	base, sized        int
	nextAsk            int
	dropAgent, dropAll bool

	entries []chatEntry
	cache   map[int]*drawnEntry // by absolute index (drawn)
	last    lastMemo            // the dock's status line (lastLine)
	input   string              // what the user is typing
	in      inputState          // its cursor and history (input.go)
	sug     suggestState        // MQL completion (complete.go)
	scroll  int                 // lines scrolled up from the end
	// selAt is the selected step's line in the transcript, -1 without
	// one; follow scrolls to it once
	selAt    int
	follow   bool
	finding  *agent.CheckData
	noted    bool // the privacy note on findings was shown
	expanded bool // the dock shows the conversation
	mql      bool // the dock's prompt runs MQL
	// commands are the agent's slash commands; menuSel is the selected
	// entry of the slash menu, which esc closes until the input changes.
	commands   []acp.AvailableCommand
	menuSel    int
	menuClosed bool
	// queued are messages for the agent waiting for its turn to end.
	queued []string
	// streamed is how much text the agent sent in this turn; cut is set
	// once it passed maxStreamed
	streamed int
	cut      bool
}

// maxStreamed is how much text of one turn is kept, more than a model's
// longest answer. The turn ends there.
const maxStreamed = 1 << 20

// The conversation keeps at most maxEntries entries and maxTranscript bytes
// of text; the oldest go first.
const (
	maxEntries    = 1000
	maxTranscript = 8 << 20
)

// size is what an entry holds, a result's run with it.
func (e chatEntry) size() int {
	n := len(e.text) + len(e.detail)
	if e.kind == chatResult && e.q != nil {
		n += len(e.q.json) + len(e.q.printed)
	}
	return n
}

// trim drops the oldest entries over the limits.
func (a *agentUI) trim() {
	if len(a.entries) == a.sized {
		return
	}
	size := 0
	for _, e := range a.entries {
		size += e.size()
	}
	drop := max(len(a.entries)-maxEntries, 0)
	for ; size > maxTranscript && drop < len(a.entries)-1; drop++ {
		size -= a.entries[drop].size()
	}
	if drop > 0 {
		a.entries = slices.Clone(a.entries[drop:])
		a.base += drop
	}
	a.sized = len(a.entries)
}

// entry is the entry with absolute index i, or nil once trimmed.
func (a *agentUI) entry(i int) *chatEntry {
	if i -= a.base; i >= 0 && i < len(a.entries) {
		return &a.entries[i]
	}
	return nil
}

// notify tells the agent what the user did, as a message of its own; while
// the agent answers, it waits for the turn to end.
func (a *agentUI) notify(text string) tea.Cmd {
	if a.session == nil {
		return nil
	}
	if a.busy || a.starting {
		a.queued = append(a.queued, text)
		return nil
	}
	return a.ask("[cnspec] " + text) // for the agent only: the user saw what happened
}

// flush sends the queued messages once the agent is idle.
func (a *agentUI) flush() tea.Cmd {
	if a.busy || len(a.queued) == 0 {
		return nil
	}
	text := strings.Join(a.queued, " ")
	a.queued = nil
	return a.notify(text)
}

// newAgentUI is the chat dock. Without an agent on this machine it runs MQL
// and slash commands, and invites the user to connect one.
func newAgentUI(found []agent.Found, catalog []forms.Connector, self string) *agentUI {
	return &agentUI{found: found, catalog: catalog, self: self, host: &host{}, open: agent.Open, mql: len(found) == 0}
}

// none tells whether no agent was found.
func (a *agentUI) none() bool { return len(a.found) == 0 }

func (a *agentUI) current() agent.Found {
	switch {
	case a.session != nil:
		return a.session.Agent
	case a.none():
		return agent.Found{Spec: agent.Spec{Name: noAgentName}}
	}
	return a.found[min(a.pick, len(a.found)-1)]
}

// setFound takes the agents found by a new look.
func (a *agentUI) setFound(found []agent.Found) {
	switch {
	case len(found) == 0:
		a.mql = true // without an agent the chat runs MQL
	case a.none():
		a.mql = false // the first agent found: asking is the default
	}
	a.found = found
	a.pick = 0
}

// down records that the agent stopped or never started: the conversation
// stays and the dock runs MQL until the user restarts or switches.
func (a *agentUI) down(err error) {
	name := a.current().Name
	if a.session != nil {
		_ = a.session.Close()
		a.session = nil
	}
	a.busy, a.starting, a.pending, a.queued, a.dropAgent = false, false, "", nil, true
	text := name + " stopped"
	if agent.AuthProblem(err) {
		text = "Sign in to " + name + ": run `" + a.current().Bin + "` once"
	}
	detail := ""
	if err != nil {
		detail = scrub(err.Error())
	}
	a.entries = append(a.entries, chatEntry{kind: chatDown, text: text, detail: detail})
	a.mql = true
}

// restart starts the agent again, after it stopped.
func (a *agentUI) restart() tea.Cmd {
	if a.none() || a.starting {
		return nil
	}
	a.mql = false
	a.entries = append(a.entries, chatEntry{kind: chatNote, text: "starting " + a.current().Name + "…"}) // a setting: named here
	return a.start()
}

// secretish are values that look like keys or tokens.
var secretish = regexp.MustCompile(`(?i)((?:key|token|secret|password|passwd|authorization|bearer)\S*[=:]\s*)\S+|\b[A-Za-z0-9_\-]{24,}\b`)

// hideSecrets hides what looks like a secret in text cnspec did not
// write, the user info of its URIs too, and drops its control characters.
func hideSecrets(s string) string {
	return clean(secretish.ReplaceAllStringFunc(noUserinfo(s), func(m string) string {
		if i := strings.IndexAny(m, "=:"); i >= 0 && i < len(m)-1 {
			return m[:i+1] + " ••••"
		}
		return "••••"
	}))
}

// scrub shortens an error for the dock and hides what looks like a secret.
func scrub(s string) string {
	s = strings.Join(strings.Fields(hideSecrets(s)), " ")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}

func (a *agentUI) close() {
	if a.session != nil {
		_ = a.session.Close()
	}
	if a.listener != nil {
		a.listener.Close()
	}
}

// ask sends text to the agent, starting the session first if needed.
func (a *agentUI) ask(text string) tea.Cmd {
	if a.none() {
		return nil // the dock opens the agents panel instead
	}
	a.busy, a.scroll, a.streamed, a.cut = true, 0, 0, false
	if a.session != nil {
		a.session.Prompt(text)
		return nil
	}
	a.pending = text
	return a.start()
}

// start starts a session; ready takes it, and sends what is pending.
func (a *agentUI) start() tea.Cmd {
	if a.starting {
		return nil
	}
	a.starting = true
	a.starts++
	n := a.starts
	f := a.found[min(a.pick, len(a.found)-1)]
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	ln := a.listener // read here: only the UI goroutine sets it, in ready
	tools := agent.Tools(a.catalog, a.host)
	if a.wrap != nil {
		tools = a.wrap(tools)
	}
	return func() tea.Msg {
		var fresh *agent.Listener
		if ln == nil {
			srv := &agent.MCPServer{Name: "cnspec", Version: cnspec.GetVersion(), Instructions: agent.ServerInstructions, Tools: tools}
			var err error
			if ln, err = agent.Listen(context.Background(), srv); err != nil {
				return agentReadyMsg{start: n, err: err}
			}
			fresh = ln
		}
		s, err := agent.Start(ctx, a.open, f, ln.Dir(), ln.Server(a.self))
		if err != nil && ctx.Err() != nil {
			err = context.Canceled // the user stopped it
		}
		return agentReadyMsg{session: s, listener: fresh, start: n, err: err}
	}
}

func (a *agentUI) wait() tea.Cmd {
	s := a.session
	return func() tea.Msg {
		select {
		case ev := <-s.Events():
			return agentEventMsg{ev, s}
		case <-s.Done():
			return nil // the session closed: its waiter ends
		}
	}
}

func (a *agentUI) ready(msg agentReadyMsg) tea.Cmd {
	if msg.start != a.starts { // the user switched agents or started over meanwhile
		if msg.session != nil {
			_ = msg.session.Close()
		}
		if msg.listener != nil {
			msg.listener.Close()
		}
		return nil
	}
	a.starting, a.cancel = false, nil
	if msg.listener != nil {
		a.listener = msg.listener
	}
	switch {
	case errors.Is(msg.err, context.Canceled):
		a.busy, a.pending = false, ""
		a.entries = append(a.entries, chatEntry{kind: chatNote, text: "stopped"})
		return nil
	case msg.err != nil:
		a.down(msg.err)
		return nil
	}
	a.session = msg.session
	if a.pending != "" {
		if a.toldIn == nil && a.told != "" {
			a.toldIn = a.session // the pending question carries the target
		}
		a.session.Prompt(a.pending)
		a.pending = ""
	} else {
		a.entries = append(a.entries, chatEntry{kind: chatNote, text: a.current().Name + " is ready"})
	}
	return a.wait()
}

// stopStart stops a session that is starting.
func (a *agentUI) stopStart() bool {
	if a.starting && a.cancel != nil {
		a.cancel()
		return true
	}
	return false
}

// event applies one session event and waits for the next.
func (a *agentUI) event(ev any) tea.Cmd {
	switch e := ev.(type) {
	case agent.UpdateEvent:
		a.update(e.Update)
	case agent.PermissionEvent:
		a.push(permissionAsk(e))
	case agent.TurnDoneEvent:
		a.busy = false
		a.finishTools()
		switch {
		case e.Err != nil && a.session != nil && !a.session.Alive():
			a.down(e.Err)
			return nil // no events come from a session that ended
		case e.Err != nil:
			a.entries = append(a.entries, chatEntry{kind: chatNote, text: "this answer could not finish: " + scrub(e.Err.Error())})
		case e.Stop == acp.StopReasonCancelled:
			a.entries = append(a.entries, chatEntry{kind: chatNote, text: "stopped"})
		case e.Stop == acp.StopReasonRefusal:
			a.entries = append(a.entries, chatEntry{kind: chatNote, text: "the agent declined to answer"})
		case e.Stop == acp.StopReasonMaxTokens || e.Stop == acp.StopReasonMaxTurnRequests:
			a.entries = append(a.entries, chatEntry{kind: chatNote, text: "the agent hit its limit for this turn"})
		}
	}
	return a.wait()
}

// finishTools marks tool calls the agent never closed as done.
func (a *agentUI) finishTools() {
	for i := range a.entries {
		if a.entries[i].kind == chatTool && a.entries[i].status != acp.ToolCallStatusFailed {
			a.entries[i].status = acp.ToolCallStatusCompleted
		}
	}
}

func (a *agentUI) appendText(kind chatKind, text string) {
	if a.cut {
		return // it goes on until it hears that the turn was cancelled
	}
	if a.streamed += len(text); a.streamed > maxStreamed {
		a.cut = true
		a.entries = append(a.entries, chatEntry{kind: chatNote, text: "the agent sent over 1 MB of text: this answer ends here"})
		if a.session != nil {
			a.session.Cancel()
		}
		return
	}
	now := time.Now()
	if n := len(a.entries); n > 0 && a.entries[n-1].kind == kind {
		e := &a.entries[n-1]
		e.text += text
		e.t1 = now
		e.chunks++
		return
	}
	a.entries = append(a.entries, chatEntry{kind: kind, text: text, t0: now, t1: now, chunks: 1})
}

// thought draws the agent's thinking: "✻ Thinking…" while it streams,
// then "✻ Thought for 4s ›", whose tap shows the text. A thought without
// text has no line.
func (a *agentUI) thought(i, width int) ([]string, []hit) {
	e := a.entries[i]
	text := strings.TrimSpace(e.text)
	if text == "" {
		return nil, nil
	}
	if a.busy && i == len(a.entries)-1 {
		frames := spinner.Dot.Frames
		return []string{styleDim.Render(frames[e.chunks%len(frames)] + " Thinking…")}, nil
	}
	took := max(e.t1.Sub(e.t0).Round(time.Second), time.Second)
	mark := " ›"
	if e.open {
		mark = " ▾"
	}
	out := stepHead(styleDim.Render("✻ "), styleDim.Render("Thought for "+elapsed(took))+styleAccent.Render(mark), width)
	hits := []hit{{0, 0, ansi.StringWidth(out[0]), fmt.Sprintf("open:%d", a.base+i)}}
	if e.open {
		out = append(out, stepBody(stepText(text, width, styleFaint.Render))...)
	}
	return out, hits
}

func (a *agentUI) update(u acp.SessionUpdate) {
	switch {
	case u.AgentMessageChunk != nil:
		if t := u.AgentMessageChunk.Content.Text; t != nil {
			a.appendText(chatAgent, clean(t.Text))
		}
	case u.AgentThoughtChunk != nil:
		if t := u.AgentThoughtChunk.Content.Text; t != nil {
			a.appendText(chatThought, clean(t.Text))
		}
	case u.AvailableCommandsUpdate != nil:
		a.setCommands(u.AvailableCommandsUpdate.AvailableCommands)
	case u.ToolCall != nil:
		a.entries = append(a.entries, chatEntry{kind: chatTool, id: string(u.ToolCall.ToolCallId), text: clean(u.ToolCall.Title), status: u.ToolCall.Status})
	case u.ToolCallUpdate != nil:
		for i := len(a.entries) - 1; i >= 0; i-- {
			e := &a.entries[i]
			if e.kind != chatTool || e.id != string(u.ToolCallUpdate.ToolCallId) {
				continue
			}
			if st, ok := u.ToolCallUpdate.Status.Value(); ok {
				e.status = st
			}
			if t, ok := u.ToolCallUpdate.Title.Value(); ok && t != "" {
				e.text = clean(t)
			}
			break
		}
	case u.Plan != nil:
		var b strings.Builder
		for _, p := range u.Plan.Entries {
			mark := "○"
			switch p.Status {
			case acp.PlanEntryStatusInProgress:
				mark = "▸"
			case acp.PlanEntryStatusCompleted:
				mark = "✓"
			}
			b.WriteString(mark + " " + strings.Join(strings.Fields(clean(p.Content)), " ") + "\n")
		}
		for i := range a.entries {
			if a.entries[i].kind == chatPlan {
				a.entries[i].text = b.String()
				return
			}
		}
		a.entries = append(a.entries, chatEntry{kind: chatPlan, text: b.String()})
	}
}

// transcript is the conversation drawn width wide; hits are its tap
// targets, by line. Each entry is drawn once per width and content
// (drawn), so a frame only joins lines.
func (a *agentUI) transcript(width int) ([]string, []hit) {
	var out []string
	var hits []hit
	a.selAt = -1
	for i, e := range a.entries {
		if e.kind == chatTool && i > 0 && a.entries[i-1].kind == chatTool {
			continue // drawn with the first of its group
		}
		lines, eh := a.drawn(i, width)
		if len(lines) == 0 {
			continue // nothing the user needs to see
		}
		if (e.kind == chatResult || e.kind == chatError) && i > 0 && a.entries[i-1].kind == chatMQL {
			// under its "ran" line
		} else if i > 0 {
			out = append(out, "")
		}
		for _, h := range eh {
			h.y += len(out)
			hits = append(hits, h)
		}
		if e.sel {
			a.selAt = len(out)
		}
		out = append(out, lines...)
	}
	if a.busy && (len(a.entries) == 0 || a.entries[len(a.entries)-1].kind != chatAgent) {
		out = append(out, "", styleDim.Render("…"))
	}
	return out, hits
}

// drawnEntry is an entry (a tool group: its calls) as drawn at a width.
type drawnEntry struct {
	width   int
	entries []chatEntry
	lines   []string
	hits    []hit
}

// drawn is entry i (with its tool group) drawn width wide, from the cache
// while the entry is unchanged; hits are relative to its first line.
func (a *agentUI) drawn(i, width int) ([]string, []hit) {
	group := a.entries[i : i+1]
	if a.entries[i].kind == chatTool {
		j := i + 1
		for j < len(a.entries) && a.entries[j].kind == chatTool {
			j++
		}
		group = a.entries[i:j]
	}
	if e := a.entries[i]; e.kind == chatScan && e.status == "" && a.live != nil {
		return a.live(e, width)
	}
	if a.entries[i].kind == chatThought && i == len(a.entries)-1 {
		return a.draw(i, width) // it streams, or just ended: not cached
	}
	if a.cache == nil || len(a.cache) > 2*len(a.entries)+64 {
		a.cache = map[int]*drawnEntry{}
	}
	key := a.base + i
	if d := a.cache[key]; d != nil && d.width == width && slices.Equal(d.entries, group) {
		return d.lines, d.hits
	}
	lines, hits := a.draw(i, width)
	a.cache[key] = &drawnEntry{width: width, entries: slices.Clone(group), lines: lines, hits: hits}
	return lines, hits
}

// draw draws entry i width wide; hits are relative to its first line.
func (a *agentUI) draw(i, width int) ([]string, []hit) {
	e := a.entries[i]
	var out []string
	var hits []hit
	switch e.kind {
	case chatUser:
		for j, l := range strings.Split(ansi.Wrap(e.text, width-2, " "), "\n") {
			lead := "  "
			if j == 0 {
				lead = styleAccent.Render("› ")
			}
			out = append(out, lead+styleStrong.Render(l))
		}
	case chatAgent:
		out = append(out, strings.Split(renderMarkdown(e.text, width), "\n")...)
	case chatThought:
		return a.thought(i, width)
	case chatTool:
		// one dim line for what the agent did; a tap shows the calls
		words := strings.Join(toolGroup(a.entries, i), ", ")
		if words == "" && !e.open {
			return nil, nil // nothing the user needs to see
		}
		if words == "" {
			words = "worked"
		}
		mark := " ›"
		if e.open {
			mark = " ▾"
		}
		out = stepHead(toolMark(groupStatus(a.entries, i)), styleDim.Render(words)+styleAccent.Render(mark), width)
		hits = append(hits, hit{0, 0, ansi.StringWidth(out[0]), fmt.Sprintf("open:%d", a.base+i)})
		if e.open {
			var body []string
			for j := i; j < len(a.entries) && a.entries[j].kind == chatTool; j++ {
				st := "running"
				switch a.entries[j].status {
				case acp.ToolCallStatusCompleted:
					st = "done"
				case acp.ToolCallStatusFailed:
					st = "did not work"
				}
				body = append(body, stepText(a.entries[j].text+" · "+st, width, styleFaint.Render)...)
			}
			out = append(out, stepBody(body)...)
		}
	case chatPlan:
		out = append(out, styleSection.Render("PLAN"))
		for _, l := range strings.Split(strings.TrimRight(e.text, "\n"), "\n") {
			out = append(out, ansi.Truncate(l, width, "…"))
		}
	case chatMQL:
		tail := ""
		if e.summary != "" {
			tail = " · " + e.summary
		}
		if e.byAgent {
			// "● ran packages { name } · 312 rows", dim: the agent's step
			mark := toolMark(acp.ToolCallStatusCompleted)
			if e.status == acp.ToolCallStatusFailed {
				mark = toolMark(acp.ToolCallStatusFailed)
			}
			out = stepHead(mark, styleDim.Render("ran "+e.text+tail), width)
			hits = append(hits, hit{0, 0, ansi.StringWidth(out[0]), fmt.Sprintf("step:%d", a.base+i)})
			if e.status == acp.ToolCallStatusFailed && e.detail != "" {
				out = append(out, stepBody(stepText(e.detail, width, styleWarn.Render))...)
			}
			break
		}
		head := styleKey.Render(e.text)
		if !strings.HasPrefix(e.text, "/") {
			head = highlightMQL(e.text) // colored as cnspec shell colors it
		}
		out = stepHead(styleAccent.Render("⏺ "), head+styleDim.Render(tail), width)
		if !strings.HasPrefix(e.text, "/") {
			hits = append(hits, hit{0, 0, ansi.StringWidth(out[0]), fmt.Sprintf("step:%d", a.base+i)})
		}
	case chatResult:
		if e.q != nil && e.summary != "" {
			// the summary, a few lines of the result, and the details
			bw := stepBodyWidth(width)
			sum := ansi.Truncate(styleDim.Render(e.summary), max(bw-len(" · Details ›"), 8), "…")
			x := stepBodyAt + ansi.StringWidth(sum) + len(" · ")
			hits = append(hits, hit{0, x, x + len("Details ›"), fmt.Sprintf("step:%d", a.base+i-1)})
			body := append([]string{sum + styleDim.Render(" · ") + styleAccent.Render("Details ›")}, resultPreview(e.text, e.q, bw)...)
			out = stepBody(body)
			break
		}
		body, more, unit := resultLines(e.text, stepBodyWidth(width))
		if !e.open && more > 0 {
			t := fmt.Sprintf("… %d more %s ›", more, unit)
			out = stepBody(append(body, styleAccent.Render(t)))
			hits = append(hits, hit{len(out) - 1, stepBodyAt, stepBodyAt + ansi.StringWidth(t), fmt.Sprintf("open:%d", a.base+i)})
			break
		}
		if e.open {
			body, _, _ = resultAll(e.text, stepBodyWidth(width))
		}
		out = stepBody(body)
	case chatSudo:
		t := e.text + " · "
		hits = append(hits, hit{len(out), ansi.StringWidth(t), ansi.StringWidth(t) + len("Reconnect with sudo"), "sudo"})
		out = append(out, ansi.Truncate(styleDim.Render(t)+styleAccent.Render("Reconnect with sudo"), width, "…"))
	case chatAsMQL:
		t := "ran as MQL · "
		hits = append(hits, hit{len(out), ansi.StringWidth(t), ansi.StringWidth(t) + len("ask instead"), fmt.Sprintf("ask-instead:%d", a.base+i)})
		out = append(out, styleDim.Render(t)+styleAccent.Render("ask instead"))
	case chatDown:
		// "Claude Code stopped · Restart · Switch · Details ›"
		x := ansi.StringWidth(e.text)
		line := styleStrong.Render(e.text)
		acts := []struct{ label, act string }{{"Restart", "restart"}, {"Switch", "switch"}}
		if e.detail != "" {
			label := "Details ›"
			if e.open {
				label = "Details ▾"
			}
			acts = append(acts, struct{ label, act string }{label, fmt.Sprintf("details:%d", a.base+i)})
		}
		for _, b := range acts {
			line += styleDim.Render(" · ")
			x += 3
			if x+ansi.StringWidth(b.label) > width { // wrap the actions
				out = append(out, line)
				line, x = "", 0
			}
			hits = append(hits, hit{len(out), x, x + ansi.StringWidth(b.label), b.act})
			line += styleAccent.Render(b.label)
			x += ansi.StringWidth(b.label)
		}
		out = append(out, ansi.Truncate(line, width, "…"))
		if e.open {
			lines := strings.Split(ansi.Wrap(e.detail, width-2, " "), "\n")
			if len(lines) > 4 {
				lines = append(lines[:4], "…")
			}
			for _, l := range lines {
				out = append(out, "  "+styleDim.Render(l))
			}
		}
	case chatFinding:
		return findingStep(e, a.base+i, width)
	case chatScan:
		if e.scan != nil {
			return scanStep(e, a.base+i, width)
		}
		return scanDone(e, width)
	case chatConnect:
		// "⏺ Connect ssh admin@box · ✓ connected"
		line := toolMark(e.status) + styleStrong.Render(e.text)
		switch e.status {
		case acp.ToolCallStatusCompleted:
			out = stepHead(toolMark(e.status), styleStrong.Render(e.text)+styleDim.Render(" · ")+styleOK.Render("✓ "+e.summary), width)
		case acp.ToolCallStatusFailed:
			out = append(out, ansi.Truncate(line, width, "…"))
			out = append(out, stepBody(stepText(e.summary, width, styleWarn.Render))...)
		default:
			out = append(out, ansi.Truncate(line, width, "…"))
			out = append(out, stepBody([]string{styleDim.Render("◌ connecting…")})...)
		}
	case chatError:
		if i > 0 && a.entries[i-1].kind == chatMQL {
			out = stepBody(stepText(e.text, width, styleError.Render))
			break
		}
		out = stepHead(styleError.Render("✗ "), styleError.Render(e.text), width)
	case chatNote:
		st := styleDim
		if e.kind == chatError {
			st = styleError
		}
		for _, l := range strings.Split(ansi.Wrap(e.text, width, " "), "\n") {
			out = append(out, st.Render(l))
		}
	}
	return out, hits
}

// toolMark leads a step's line, as a coding agent marks the tools it
// runs: ⏺ while it runs or when done, ✗ when it failed.
func toolMark(st acp.ToolCallStatus) string {
	switch st {
	case acp.ToolCallStatusFailed:
		return styleWarn.Render("✗ ")
	case acp.ToolCallStatusCompleted:
		return styleOK.Render("⏺ ")
	}
	return styleAccent.Render("⏺ ")
}

// groupStatus is a tool group's state: done once every call ended. A
// call that failed is the agent's to recover from, not a failed step: the
// calls a tap opens say which.
func groupStatus(entries []chatEntry, i int) acp.ToolCallStatus {
	for j := i; j < len(entries) && entries[j].kind == chatTool; j++ {
		if st := entries[j].status; st != acp.ToolCallStatusCompleted && st != acp.ToolCallStatusFailed {
			return acp.ToolCallStatusInProgress
		}
	}
	return acp.ToolCallStatusCompleted
}

// resultLinesShown is how much of a query result shows until "… more":
// rows of a table, lines of text.
const resultLinesShown = 8

// toolGroup words the agent's tool calls from i on for the user; a call
// whose effect shows anyway, like a query's "ran" line, has none.
func toolGroup(entries []chatEntry, i int) []string {
	var words []string
	for j := i; j < len(entries) && entries[j].kind == chatTool; j++ {
		w := toolWords(entries[j].text)
		if w != "" && !slices.Contains(words, w) {
			words = append(words, w)
		}
	}
	return words
}

// toolWords says what a tool call did, for the user.
func toolWords(title string) string {
	name := title
	for _, p := range []string{"cnspec: ", "mcp__cnspec__", "cnspec/", "cnspec."} {
		if rest, ok := strings.CutPrefix(name, p); ok {
			name = rest
			break
		}
	}
	name = strings.Fields(name + " ")[0]
	switch name {
	case "query", "mql-run":
		return "" // its "ran" line says it
	case "search":
		return "looked up what cnspec can scan"
	case "scan":
		return "opened a form"
	case "findings", "query_details":
		return "read the results"
	case "show":
		return "" // its finding shows in the chat
	case "close_cnspec":
		return "asked to close cnspec"
	case "version":
		return "checked cnspec's version"
	case "policy_details":
		return "read a policy"
	}
	if strings.HasPrefix(name, "mql-") {
		return "checked the MQL"
	}
	return strings.ReplaceAll(name, "_", " ")
}

// resultPreview is the few lines of a result under its summary: a small
// table, a value or how an assertion went; none when the summary says it
// all.
func resultPreview(text string, q *queryInfo, width int) []string {
	var v any
	if json.Unmarshal([]byte(q.json), &v) == nil {
		switch v.(type) {
		case []any:
			if t, _ := resultTable(v, width, previewRows, q.src); t != nil {
				return t
			}
		case map[string]any:
		default:
			if !strings.Contains(strings.TrimSpace(q.printed), "\n") {
				return nil // a value: the summary is it
			}
		}
	}
	lines, more, _ := resultCapped(text, width, previewRows+1)
	if more > 0 {
		lines = append(lines, styleDim.Render("…"))
	}
	return lines
}

// previewRows is how many rows of a result show under its summary.
const previewRows = 2

// fieldOrder sorts a result's fields as the query's block asks for them,
// by name without one.
func fieldOrder(cols []string, src string) []string {
	block := src
	if i := strings.LastIndex(src, "{"); i >= 0 {
		block = src[i:]
	}
	at := func(c string) int {
		if i := strings.Index(block, c); i >= 0 && src != "" {
			return i
		}
		return len(block)
	}
	slices.SortStableFunc(cols, func(a, b string) int {
		if d := at(a) - at(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	return cols
}

// resultLines draws a query result: rows of fields as a table, anything
// else as JSON or its text.
func resultLines(s string, width int) (lines []string, more int, unit string) {
	return resultCapped(s, width, resultLinesShown)
}

// resultAll is the whole result.
func resultAll(s string, width int) ([]string, int, string) {
	return resultCapped(s, width, -1)
}

// resultCapped is a result with at most limit rows of a table or lines of
// text (all of it below 0); more counts what was left out.
func resultCapped(s string, width, limit int) (lines []string, more int, unit string) {
	var v any
	if json.Unmarshal([]byte(s), &v) == nil {
		if t, more := resultTable(v, width, limit, ""); t != nil {
			return t, more, "rows"
		}
	}
	var out []string
	for _, l := range strings.Split(clean(resultText(s)), "\n") {
		for _, w := range strings.Split(ansi.Wrap(l, width, " "), "\n") {
			out = append(out, printedLine(w))
		}
	}
	if limit >= 0 && len(out) > limit {
		return out[:limit], len(out) - limit, "lines"
	}
	return out, 0, "lines"
}

// resultTable is a list of objects with plain values as a table; nil when
// the result is not one.
func resultTable(v any, width, limit int, src string) ([]string, int) {
	l, ok := v.([]any)
	if ok && len(l) == 1 { // a block's result: {"packages": [...]}
		if obj, ok := l[0].(map[string]any); ok && len(obj) == 1 {
			for _, inner := range obj {
				if il, ok := inner.([]any); ok {
					l = il
				}
			}
		}
	}
	if !ok || len(l) == 0 {
		return nil, 0
	}
	var cols []string
	for _, row := range l {
		obj, ok := row.(map[string]any)
		if !ok {
			return nil, 0
		}
		for k, val := range obj {
			switch val.(type) {
			case map[string]any, []any:
				return nil, 0
			}
			if !slices.Contains(cols, k) {
				cols = append(cols, k)
			}
		}
	}
	cols = fieldOrder(cols, src)
	cell := func(x any) string {
		if x == nil {
			return ""
		}
		s := strings.Join(strings.Fields(clean(fmt.Sprint(x))), " ")
		return strings.ReplaceAll(s, "|", "\\|")
	}
	var head []string
	for _, c := range cols {
		head = append(head, cell(c))
	}
	md := []string{"| " + strings.Join(head, " | ") + " |", "|" + strings.Repeat(" --- |", len(cols))}
	more := 0
	if limit >= 0 && len(l) > limit {
		l, more = l[:limit], len(l)-limit
	}
	for _, row := range l {
		obj := row.(map[string]any)
		var cells []string
		for _, c := range cols {
			cells = append(cells, cell(obj[c]))
		}
		md = append(md, "| "+strings.Join(cells, " | ")+" |")
	}
	return compactTable(md, width), more
}

// withTarget puts the current target before a question when the session
// has not heard of it yet: the agent's query and scan act on it. The line
// names the target as the chip does, without user info or secrets.
func (m *model) withTarget(text string) string {
	a := m.agent
	name := "none: no target is connected"
	if c := m.shell.active; c != nil {
		name = c.name()
		label := nameLine(targetLabel(c.cmd))
		if !(c.local && name == localLabel) && name != label {
			// what the target calls itself, not words of cnspec or the user
			name = strconv.Quote(name)
		}
		if label != c.name() {
			name += " (" + label + ")"
		}
		name += fmt.Sprintf(", connection %d", c.id)
	}
	if a.session != nil && a.session == a.toldIn && a.told == name {
		return text
	}
	a.told, a.toldIn = name, a.session
	return "[cnspec] The current target is " + name + ".\n\n" + text
}
