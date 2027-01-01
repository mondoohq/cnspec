// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	acp "github.com/coder/acp-go-sdk"
	"go.mondoo.com/cnspec/cli/launcher/agent"
)

// Asks are decisions the user makes in the dock before something runs: an
// agent's query that runs commands, a permission the agent asks for, and
// the user's own commands that change cnspec (sign out, install a
// provider, export a report). An ask takes over the dock wherever the dock
// shows: its question, its full text (the whole MQL, say) and two buttons,
// the safe one focused. It answers only to a tap on a button or enter on
// the focused one, and ignores keys and taps for a moment after it shows,
// so typing meant for the prompt never answers it. Asks queue: a second
// one waits for the first, and gets its own moment.

// ask is one decision.
type ask struct {
	id      int
	title   string // the question
	detail  string // shown in full under it, e.g. the query
	yes, no string // the buttons
	agent   bool   // the agent asked: dropped when its session ends
	since   time.Time
	onYes   bool // the focused button; no by default
	nudged  bool // a key that answers nothing was pressed
	unread  bool // the end of detail was not on screen yet
	read    bool // it was
	page    int  // the lines of detail on screen
	// policy: it is about the draft of the policy, which the keys scroll in the
	// pane; show has it over the screen where there is no room beside the chat
	policy, show bool
	// done acts on the answer; it runs on the UI goroutine.
	done func(m *model, yes bool) tea.Cmd
}

// askGrace is how long an ask ignores keys and taps once it shows.
const askGrace = 300 * time.Millisecond

// now is the clock asks use; tests move it.
var now = time.Now

// push queues an ask.
func (a *agentUI) push(k ask) {
	a.nextAsk++
	k.title, k.detail = showHidden(k.title), showHidden(k.detail)
	k.id, k.since = a.nextAsk, now()
	a.asks = append(a.asks, &k)
	a.scroll = 0
}

// showHidden writes the characters that do not show (hiddenRune) as escapes,
// so that text reads as what it is.
func showHidden(s string) string {
	if !strings.ContainsFunc(s, hiddenRune) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if hiddenRune(r) {
			fmt.Fprintf(&b, `\u{%x}`, r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// asking is the ask the dock shows, or nil.
func (a *agentUI) asking() *ask {
	if len(a.asks) == 0 {
		return nil
	}
	return a.asks[0]
}

// settled tells whether the ask has shown long enough to take an answer.
func (k *ask) settled() bool { return now().Sub(k.since) >= askGrace }

// answerAsk answers the shown ask, unless it only just appeared.
func (m *model) answerAsk(yes bool) tea.Cmd {
	a := m.agent
	k := a.asking()
	if k == nil || (yes && !k.settled()) {
		return nil
	}
	if yes && k.unread {
		k.nudged = true
		return nil
	}
	a.asks = a.asks[1:]
	a.scroll = 0
	if next := a.asking(); next != nil {
		next.since = now() // its own moment before it takes an answer
	}
	return k.done(m, yes)
}

// dropAsks answers no to the asks of the agent (agent true) or of the user,
// e.g. when the session they belong to ends.
func (m *model) dropAsks(agentAsks bool) {
	a := m.agent
	var keep []*ask
	for _, k := range a.asks {
		if k.agent != agentAsks {
			keep = append(keep, k)
			continue
		}
		k.done(m, false)
	}
	a.asks = keep
	if next := a.asking(); next != nil {
		next.since = now()
	}
}

// askKey handles a key while an ask shows: the arrows and tab move between
// the buttons, enter presses the focused one, esc says no. Every other key
// is swallowed: no letter answers an ask or moves its focus.
func (m *model) askKey(k tea.KeyMsg) tea.Cmd {
	a := m.agent
	q := a.asking()
	if !q.settled() && k.String() != "esc" {
		return nil
	}
	if q.policy && m.askPolicyKey(q, k.String()) {
		return nil
	}
	switch k.String() {
	case "left", "right", "tab", "shift+tab":
		q.onYes = !q.onYes
	case "enter":
		return m.answerAsk(q.onYes)
	case "esc":
		return m.answerAsk(false)
	case "up":
		a.scroll = max(a.scroll-1, 0)
	case "down":
		a.scroll++
	case "pgup":
		a.scroll = max(a.scroll-max(q.page, 1), 0)
	case "pgdown":
		a.scroll += max(q.page, 1) // a page, so that no line is skipped
	default:
		q.nudged = true // the key help says how to answer
	}
	return nil
}

// askPolicyKey handles the keys that show and scroll the policy an ask is
// about; it reports whether it used the key.
func (m *model) askPolicyKey(q *ask, key string) bool {
	p := m.details
	if !m.showsPolicy() {
		if key == "v" {
			m.viewPolicy(q)
		}
		return key == "v"
	}
	page := max(p.bodyH-1, 1)
	to := p.top
	switch key {
	case "pgup":
		to -= page
	case "pgdown":
		to += page
	case "home":
		to = 0
	case "end":
		to = len(p.body)
	case "up", "down":
		if q.page > 0 && !q.show {
			return false // the question is longer than its room
		}
		to += map[string]int{"up": -1, "down": 1}[key]
	default:
		if q.show && (key == "esc" || key == "enter" || key == "v") {
			m.details, q.show = nil, false // back to the question
		}
		return q.show || key == "v" || m.details == nil
	}
	p.moved = true
	p.top = min(max(to, 0), max(len(p.body)-p.bodyH, 0))
	p.cur = p.top
	return true
}

// askView draws the shown ask, w wide, at most h lines; hits are relative
// to its first line.
func (m *model) askView(w, h int) ([]string, []hit) {
	k := m.agent.asking()
	title := k.title
	if n := len(m.agent.asks); n > 1 {
		title += fmt.Sprintf(" (1 of %d)", n)
	}
	var lines []string
	k.page = 0
	if k.policy {
		h-- // its own line, below
	}
	for _, l := range strings.Split(ansi.Wrap(title, w-2, " "), "\n") {
		lines = append(lines, " "+styleWarn.Bold(true).Render(l))
	}
	if k.detail != "" {
		var detail []string
		for _, l := range strings.Split(k.detail, "\n") {
			for _, wl := range strings.Split(ansi.Wrap(l, w-4, " "), "\n") {
				detail = append(detail, "   "+styleKey.Render(wl))
			}
		}
		room := max(h-len(lines)-2, 1)
		if len(detail) > room { // scroll it with ↑↓; the buttons stay
			shown := max(room-1, 1) // the marker has its own line
			k.page = shown
			off := min(m.agent.scroll, len(detail)-shown)
			m.agent.scroll = off
			end := off + shown
			below := len(detail) - end
			detail = detail[off:end:end]
			if room > 1 {
				detail = append(detail, styleDim.Render(ansi.Truncate(fmt.Sprintf("   ↑↓ more · %d above, %d below", off, below), w, "")))
			}
			k.read = k.read || below == 0
		} else {
			k.read = true
		}
		k.unread = !k.read
		lines = append(lines, detail...)
	}
	var hits []hit
	if k.policy {
		if m.showsPolicy() {
			lines = append(lines, styleDim.Render(ansi.Truncate("   The whole policy is beside this · pgup/pgdn scroll it", w, "…")))
		} else {
			t := ansi.Truncate("Show the whole policy ›", max(w-9, 0), "…")
			hits = append(hits, hit{len(lines), 3, 3 + ansi.StringWidth(t), fmt.Sprintf("ask-show:%d", k.id)})
			lines = append(lines, "   "+styleAccent.Render(t)+styleDim.Render("  (v)"))
		}
	}
	button := func(label string, focused bool) string {
		if focused {
			return stylePrimary.Render("› " + label + " ‹")
		}
		return styleButton.Render("  " + label + "  ")
	}
	no, yes := button(k.no, !k.onYes), button(k.yes, k.onYes)
	nw, yw := ansi.StringWidth(no), ansi.StringWidth(yes)
	y := len(lines)
	hint := styleDim.Render("  tab · enter · esc")
	switch {
	case k.nudged && k.unread:
		hint = styleWarn.Render("  read it to the end first: ↓ · esc " + strings.ToLower(k.no))
	case k.nudged:
		hint = styleWarn.Render("  answer first: enter " + strings.ToLower(map[bool]string{true: k.yes, false: k.no}[k.onYes]) + " · tab switch")
	}
	line := " " + yes + "  " + no + hint
	lines = append(lines, ansi.Truncate(line, w, ""))
	return lines, append(hits,
		hit{y, 1, 1 + yw, fmt.Sprintf("ask-yes:%d", k.id)},
		hit{y, 3 + yw, 3 + yw + nw, fmt.Sprintf("ask-no:%d", k.id)})
}

// askTap answers the ask id from a tap on one of its buttons.
func (m *model) askTap(id int, yes bool) tea.Cmd {
	k := m.agent.asking()
	if k == nil || k.id != id || !k.settled() {
		return nil
	}
	return m.answerAsk(yes)
}

// confirm asks before one of the user's commands runs.
func (m *model) confirm(question, yes string, run tea.Cmd) {
	a := m.agent
	a.push(ask{title: question, yes: yes, no: "Cancel", done: func(m *model, ok bool) tea.Cmd {
		if !ok {
			m.note(question + " · kept as is")
			return nil
		}
		m.note(question + " · " + strings.ToLower(yes) + "…")
		return run
	}})
}

// permissionAsk is a permission the agent asks for, as an ask.
func permissionAsk(e agent.PermissionEvent) ask {
	title := "a tool"
	if t, ok := e.Request.ToolCall.Title.Value(); ok && t != "" {
		title = clean(t)
	}
	return ask{title: "The agent wants to use " + title, yes: "Allow once", no: "Deny", agent: true,
		done: func(m *model, yes bool) tea.Cmd {
			id := acp.PermissionOptionId("")
			if yes {
				id, _ = agent.AllowOnce(e.Request.Options)
			}
			verdict := "rejected"
			if id != "" {
				verdict = "allowed once"
			}
			m.note(verdict + ": " + title)
			e.Reply <- id
			return nil
		}}
}

// Offers: the agent's tools never move the focus, switch the screen or
// replace a form or the sign-in. What a tool wants to open (a form, a
// scan) waits in the dock as an offer, one line the user taps, or opens
// with ctrl+o; a newer offer of the same kind replaces the older.

// offer is something an agent's tool wants to show.
type offer struct {
	id    int
	kind  string // "form", "scan", "finished", "draft", "saved"
	label string // "Open the SSH form the agent proposed"
	open  func(m *model) tea.Cmd
}

// offer adds an offer, replacing one of its kind.
func (a *agentUI) offer(o offer) {
	a.nextAsk++
	o.id = a.nextAsk
	a.offers = append(slicesDeleteKind(a.offers, o.kind), o)
}

func slicesDeleteKind(offers []offer, kind string) []offer {
	var out []offer
	for _, o := range offers {
		if o.kind != kind {
			out = append(out, o)
		}
	}
	return out
}

// takeOffer opens the offer id, or the newest one for id 0.
func (m *model) takeOffer(id int) tea.Cmd {
	a := m.agent
	for i := len(a.offers) - 1; i >= 0; i-- {
		if o := a.offers[i]; id == 0 || o.id == id {
			a.offers = append(a.offers[:i:i], a.offers[i+1:]...)
			return o.open(m)
		}
	}
	return nil
}

// offerLine is the newest offer as a tappable line, if there is one; its
// hit is on row 0.
func (m *model) offerLine(w int) (string, []hit, bool) {
	a := m.agent
	if len(a.offers) == 0 {
		return "", nil, false
	}
	o := a.offers[len(a.offers)-1]
	t := " " + o.label + " ›"
	if n := len(a.offers) - 1; n > 0 {
		t += fmt.Sprintf(" (+%d)", n)
	}
	t = ansi.Truncate(t, w, "…")
	return styleAccent.Bold(true).Render(t), []hit{{0, 0, ansi.StringWidth(t), fmt.Sprintf("offer:%d", o.id)}}, true
}
