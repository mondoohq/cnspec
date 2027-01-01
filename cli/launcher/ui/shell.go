// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	acp "github.com/coder/acp-go-sdk"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
	"go.mondoo.com/mql/providers"
)

// Connections: connecting to a target is one step, and the connection
// serves both MQL and scans. The user connects from a scan form (Connect)
// or with /connect; a scan's target is connected on its first query. Each
// open connection is listed under Connected and has a target view
// (target.go); MQL runs on the active one, on the asset picked there.
//
// The user types MQL in the chat dock's MQL mode, or after ">"; the agent
// runs it with the query tool, and the dock shows every query it runs with
// its result. An agent's query that uses a resource that runs command lines
// or scripts (mqlshell.Approval) waits for the user to approve it, with the
// whole query shown (asks.go). In approve mode, so does one that contacts the
// network (mqlshell.Network). The user's own queries run as typed.
// The permissions of the user's mondoo.yml apply to both.
//
// A connection keeps the form's values, secrets included, in memory only,
// so that a scan of the target never asks for them again. Scans still run
// as their own cnspec process with those values: the scanner connects by
// itself and cannot take an open connection.

// noTarget is the error of a query with nothing to run on: only after the
// user disconnected this computer.
const noTarget = "connect a target first (call scan or ask the user)"

// localLabel is this computer's connection, there from the start.
const localLabel = "This computer"

// connection is a target cnspec connects to.
type connection struct {
	id         int
	cmd        command // the form's values, secrets included: memory only
	session    *mqlshell.Session
	connecting bool
	err        string
	waiting    []pendingQuery
	details    []detail // of the current asset
	// open is set once it connected on purpose: it is listed under
	// Connected until the user disconnects.
	open bool
	// local is this computer, connected on first use without a form.
	local bool
	// entry is its connect entry in the chat, while it is drawn
	entry string
}

// name is what the connection is to, for the user.
func (c *connection) name() string {
	if c.local && (c.session == nil || len(c.session.Assets()) <= 1) {
		return localLabel
	}
	if c.session != nil {
		return nameLine(c.session.Name)
	}
	return nameLine(targetLabel(c.cmd))
}

// maxName is how wide a name shows.
const maxName = 100

// nameLine is a name as the target gives it, for the screen, a question or
// the agent: on one line, without characters that do not show, and not
// longer than a name needs.
func nameLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if hiddenRune(r) {
			return -1
		}
		return r
	}, clean(s))
	return ansi.Truncate(strings.Join(strings.Fields(s), " "), maxName, "…")
}

// hiddenRune tells whether a character shows as nothing or changes how the
// text around it shows: the zero-width ones, and those that set the writing
// direction or end a line.
func hiddenRune(r rune) bool { return unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) }

type shellState struct {
	conns  []*connection
	active *connection // where MQL runs
	nextID int
	// connect connects to a target; tests replace it.
	connect func(c command) (*mqlshell.Session, error)
	// opened counts connections opened, for tests.
	opened int
	// details asks a session about its asset; tests replace it.
	details func(context.Context, *mqlshell.Session) []detail
	// localOff is set when the user disconnected this computer.
	localOff bool
	// compiles tells whether text is MQL cnspec can run; tests replace it.
	compiles func(string) bool
}

type pendingQuery struct {
	agent      bool
	byAgent    bool // the agent wrote src; the user can be the one who runs it again
	src, asset string
	conn       string // the agent's connection: an id or a name
	reply      chan queryReply
	entry      int    // its line in the dock, -1 without one
	local      bool   // it runs on this computer
	silent     bool   // cnspec's own: not in the dock
	check      string // the title of the check it tries
	approved   bool   // the user approved the commands it runs
	onAsset    int    // the asset they approved it for
	took       time.Duration
	target     string // where it ran
}

// userMaxBytes caps the result of the user's own queries.
const userMaxBytes = 1 << 20

// queryInfo is a query's run as the details pane shows it. Its result is
// what the agent got, already capped and with secrets scrubbed.
type queryInfo struct {
	src, target   string
	json, printed string
	summary       string
	took          time.Duration
	at            time.Time
	byAgent       bool
}

type queryReply struct {
	out string
	err error
	// verdict is the result read as a check, target where it ran
	verdict mqlshell.Verdict
	target  string
}

type (
	// connectMsg asks to connect to a form's target.
	connectMsg struct{ cmd command }
	// queryRequestMsg is the agent's query; the UI answers on reply.
	queryRequestMsg struct {
		mql, asset, conn string
		reply            chan queryReply
		// silent is cnspec's own query, for the tools: not in the dock
		silent bool
		// quiet is the agent's query, with all its rules, but not in the dock
		quiet bool
		// check is the title of the check the query tries
		check string
	}
	shellReadyMsg struct {
		conn    *connection
		session *mqlshell.Session
		err     error
	}
	queryDoneMsg struct {
		pendingQuery
		res mqlshell.Result
		err error
	}
)

func connectShell(c command) (*mqlshell.Session, error) {
	asset, err := parseAsset(c)
	if err != nil {
		return nil, err
	}
	return mqlshell.Connect(context.Background(), asset, c.secretValues)
}

// sameTarget tells whether two commands reach the same target the same
// way.
func sameTarget(a, b command) bool {
	return a.conn.Name == b.conn.Name && slices.Equal(a.targetArgv(), b.targetArgv()) &&
		slices.Equal(a.env, b.env) && slices.Equal(a.secretValues, b.secretValues)
}

// connTo is the connection to c's target, or nil.
func (m *model) connTo(c command) *connection {
	for _, conn := range m.shell.conns {
		if sameTarget(conn.cmd, c) {
			return conn
		}
	}
	return nil
}

// setTarget makes c's target the active one, reusing its connection when
// there is one; a new one connects on its first query.
func (m *model) setTarget(c command) *connection {
	s := &m.shell
	if conn := m.connTo(c); conn != nil {
		s.active = conn
		return conn
	}
	s.nextID++
	conn := &connection{id: s.nextID, cmd: c}
	if isLocalDefault(c) {
		conn.local, conn.open, s.localOff = true, true, false
	}
	s.conns = append(s.conns, conn)
	s.active = conn
	return conn
}

// isLocalDefault tells whether a command is this computer as it is, the
// way cnspec shell runs without arguments.
func isLocalDefault(c command) bool {
	return c.conn.Name == "local" && slices.Equal(c.targetArgv(), []string{"scan", "local"}) && len(c.env) == 0 && len(c.secretValues) == 0
}

// addLocal adds this computer's connection, the default target, which
// connects on its first query.
func (m *model) addLocal(catalog []forms.Connector) {
	i := slices.IndexFunc(catalog, func(c forms.Connector) bool { return c.Name == "local" })
	if i < 0 {
		return
	}
	cmd, err := newForm(catalog[i], nil).command()
	if err != nil {
		return
	}
	m.setTarget(cmd)
}

// disconnect closes a connection and forgets it, secrets and all.
func (m *model) disconnect(c *connection) {
	s := &m.shell
	c.session.Close()
	c.session, c.connecting = nil, false
	s.conns = slices.DeleteFunc(s.conns, func(x *connection) bool { return x == c })
	if c.local {
		s.localOff = true
	}
	if s.active == c {
		s.active = nil
		for _, o := range slices.Backward(s.conns) {
			if o.open {
				s.active = o
				break
			}
		}
	}
	for _, q := range c.waiting {
		m.queryDone(queryDoneMsg{pendingQuery: q, err: fmt.Errorf("the connection to %s was closed", c.name())})
	}
	c.waiting = nil
	m.syncSession()
}

// closeShell closes every connection, when cnspec quits.
func (m *model) closeShell() {
	for _, c := range m.shell.conns {
		c.session.Close()
		c.session = nil
	}
	m.shell.conns, m.shell.active = nil, nil
}

// openConns are the connections listed under Connected.
func (m *model) openConns() []*connection {
	var out []*connection
	for _, c := range m.shell.conns {
		if c.open {
			out = append(out, c)
		}
	}
	return out
}

// targetName is what MQL runs on, for the user.
func (m *model) targetName() string {
	if c := m.shell.active; c != nil {
		return c.name()
	}
	return ""
}

// findConn is the connection an id or a name means. A number is always an
// id: a target can have any name, a number too.
func (m *model) findConn(ref string) *connection {
	ref = strings.TrimPrefix(strings.TrimSpace(ref), "#")
	if id, err := strconv.Atoi(ref); err == nil {
		return m.connByID(id)
	}
	for _, c := range m.shell.conns {
		if strings.EqualFold(c.name(), ref) || c.session != nil && strings.EqualFold(c.session.Name, ref) {
			return c
		}
	}
	for _, c := range m.shell.conns {
		if strings.Contains(strings.ToLower(c.name()+" "+targetLabel(c.cmd)), strings.ToLower(ref)) {
			return c
		}
	}
	return nil
}

// query runs MQL from the user (agent false) or the agent, after the
// connection opens if it has to.
func (m *model) query(q pendingQuery) tea.Cmd {
	q.entry = -1
	q.byAgent = q.byAgent || q.agent
	if !q.silent {
		q.entry = m.agent.base + len(m.agent.entries)
		m.agent.entries = append(m.agent.entries, chatEntry{kind: chatMQL, text: clean(q.src), byAgent: q.byAgent, check: visible(q.check), summary: "running…"})
	}
	c := m.shell.active
	if q.conn != "" {
		if c = m.findConn(q.conn); c == nil {
			return m.queryDone(queryDoneMsg{pendingQuery: q, err: fmt.Errorf("no connection %q; cnspec has %s", q.conn, m.connList())})
		}
	}
	switch {
	case c == nil:
		return m.queryDone(queryDoneMsg{pendingQuery: q, err: fmt.Errorf("%s", noTarget)})
	case c.session == nil:
		q.local = c.local
		c.waiting = append(c.waiting, q)
		return m.connectConn(c)
	case q.asset != "" && !matchName(c.session.Name, q.asset):
		return m.queryDone(queryDoneMsg{pendingQuery: q, err: fmt.Errorf("cnspec is connected to %s, not %s", nameLine(c.session.Name), q.asset)})
	}
	q.local = c.local
	return m.runOnly(q, c)
}

func matchName(name, asked string) bool {
	return strings.EqualFold(asked, name) || strings.Contains(strings.ToLower(name), strings.ToLower(asked))
}

// connList names the connections, for an error.
func (m *model) connList() string {
	if len(m.shell.conns) == 0 {
		return "none"
	}
	var names []string
	for _, c := range m.shell.conns {
		names = append(names, fmt.Sprintf("#%d %s", c.id, c.name()))
	}
	return strings.Join(names, ", ")
}

// connectConn opens a connection, unless it is open or opening.
func (m *model) connectConn(c *connection) tea.Cmd {
	if c.connecting || c.session != nil {
		return nil
	}
	c.connecting, c.err = true, ""
	if !c.local { // this computer is just there: its "ran" lines say enough
		c.entry = fmt.Sprintf("conn:%d:%d", c.id, m.shell.opened)
		m.agent.entries = append(m.agent.entries, chatEntry{kind: chatConnect, id: c.entry,
			text: strings.Join(strings.Fields("Connect "+c.cmd.conn.Name+" "+strings.TrimPrefix(targetLabel(c.cmd), titleOf(c.cmd.conn))), " ")})
	}
	connect, target := m.shell.connect, c.cmd
	if connect == nil {
		connect = connectShell
	}
	m.shell.opened++
	return func() tea.Msg { // the prompt says "connecting to …" meanwhile
		sess, err := connect(target)
		return shellReadyMsg{c, sess, err}
	}
}

// shellReady takes the new connection and runs the queries that waited.
func (m *model) shellReady(msg shellReadyMsg) tea.Cmd {
	c := msg.conn
	if !slices.Contains(m.shell.conns, c) {
		msg.session.Close() // disconnected meanwhile
		return nil
	}
	if msg.err != nil { // it can quote what the user typed
		msg.err = errors.New(mqlshell.Hide(msg.err.Error(), m.secrets()))
	}
	c.connecting = false
	waiting := c.waiting
	c.waiting = nil
	m.connectDone(c, msg)
	if msg.err != nil {
		c.err = scrub(msg.err.Error())
		var cmds []tea.Cmd
		for _, q := range waiting {
			cmds = append(cmds, m.queryDone(queryDoneMsg{pendingQuery: q, err: fmt.Errorf("cannot connect to %s: %s", c.name(), c.err)}))
		}
		m.syncSession()
		return tea.Batch(cmds...)
	}
	c.session = msg.session
	if p := mqlshell.UserRule(); len(p.Permissions.Deny)+len(p.Permissions.Allow) > 0 {
		for _, w := range mqlshell.Unknown(providers.Coordinator.Schema(), p) {
			m.note("warning: " + w)
		}
	}
	m.syncSession()
	cmds := []tea.Cmd{m.fetchDetails(c)}
	for _, q := range waiting {
		cmds = append(cmds, m.runOnly(q, c))
	}
	return tea.Batch(cmds...)
}

// connectDone ends c's connect entry: connected, or why not.
func (m *model) connectDone(c *connection, msg shellReadyMsg) {
	if c.entry == "" {
		return
	}
	for i := range m.agent.entries {
		if e := &m.agent.entries[i]; e.kind == chatConnect && e.id == c.entry {
			e.status, e.summary = acp.ToolCallStatusCompleted, "connected"
			if msg.err != nil {
				e.status, e.summary = acp.ToolCallStatusFailed, scrub(msg.err.Error())
			} else if msg.session != nil && msg.session.Name != "" {
				e.summary = "connected to " + nameLine(msg.session.Name)
			}
		}
	}
	c.entry = ""
}

// runOnly runs a query that is already in the dock.
func (m *model) runOnly(q pendingQuery, c *connection) tea.Cmd {
	sess := c.session
	rules := []mqlshell.Rule{mqlshell.UserRule()}
	mode := m.mode()
	return func() tea.Msg {
		if q.byAgent && !q.approved {
			needs, err := sess.Needs(q.src, mode)
			if err != nil { // not known what it runs: it does not run
				return queryDoneMsg{pendingQuery: q, err: err}
			}
			if !needs.None() {
				return approveMsg{q, c, needs}
			}
		}
		q.target = c.name()
		start := time.Now()
		capped := mqlshell.DefaultMaxBytes // what the agent reads
		if !q.agent {
			capped = userMaxBytes // the user's own: the details pane shows it all
		}
		var res mqlshell.Result
		var err error
		if q.approved {
			res, err = sess.RunOn(context.Background(), q.onAsset, q.src, capped, rules...)
		} else {
			res, err = sess.RunCapped(context.Background(), q.src, capped, rules...)
		}
		q.took = time.Since(start)
		return queryDoneMsg{pendingQuery: q, res: res, err: err}
	}
}

// approveMsg is an agent's query that needs approval: it waits for the user.
type approveMsg struct {
	q     pendingQuery
	conn  *connection
	needs mqlshell.Needed
}

// approve asks the user whether the agent's query may run, showing all of
// it; until then its "ran" line says it waits.
func (m *model) approve(msg approveMsg) tea.Cmd {
	q, c := msg.q, msg.conn
	if c.session != nil { // the asset the question names
		q.onAsset = c.session.Current()
	}
	if ran := m.ranLine(q); ran != nil {
		ran.summary = "waits for you"
	}
	m.agent.push(ask{
		title:  approveTitle(msg.needs, c.name()),
		detail: visible(q.src), yes: "Run", no: "Deny", agent: q.agent,
		done: func(m *model, yes bool) tea.Cmd {
			switch {
			case !yes:
				return m.queryDone(queryDoneMsg{pendingQuery: q, err: deniedErr(msg.needs)})
			case !slices.Contains(m.shell.conns, c) || c.session == nil:
				return m.queryDone(queryDoneMsg{pendingQuery: q, err: fmt.Errorf("the connection to %s was closed", c.name())})
			}
			if ran := m.ranLine(q); ran != nil {
				ran.summary = "running…"
			}
			q.approved = true
			return m.runOnly(q, c)
		}})
	return nil
}

// mode is what the agent's queries wait for the user for.
func (m *model) mode() mqlshell.Mode {
	if m.opts.Mode == "" {
		return mqlshell.ModeAuto
	}
	return m.opts.Mode
}

// setMode switches the mode. Queries that already wait keep waiting.
func (m *model) setMode(mode mqlshell.Mode) {
	m.opts.Mode = mode
	m.note(modeText(mode))
}

// modeText says what a mode asks for.
func modeText(mode mqlshell.Mode) string {
	if mode == mqlshell.ModeApprove {
		return "approve mode: the agent's queries that contact the network or run commands wait for your approval"
	}
	return "auto mode: the agent's queries that run commands wait for your approval; its other queries run"
}

// approveTitle is the question about a query that needs approval.
func approveTitle(n mqlshell.Needed, target string) string {
	what := "contacts the network"
	if len(n.Commands) > 0 {
		what = "runs commands on " + target
		if len(n.Network) > 0 {
			what += " and contacts the network"
		}
	}
	return fmt.Sprintf("The agent's query %s (%s). Run it?", what, strings.Join(n.Uses(), ", "))
}

// deniedErr tells the agent the user denied its query, and why it asked.
func deniedErr(n mqlshell.Needed) error {
	var why []string
	if len(n.Commands) > 0 {
		why = append(why, strings.Join(n.Commands, ", ")+", which runs commands on the target")
	}
	if len(n.Network) > 0 {
		why = append(why, strings.Join(n.Network, ", ")+", which contacts the network")
	}
	return fmt.Errorf("the user denied this query: it uses %s", strings.Join(why, ", and "))
}

// ranLine is a query's line in the dock, or nil.
func (m *model) ranLine(q pendingQuery) *chatEntry {
	a := m.agent
	if e := a.entry(q.entry); q.entry >= 0 && e != nil && e.kind == chatMQL {
		return e
	}
	return nil
}

// queryDone shows a query's result in the dock and answers the agent. The
// user sees the result under its "ran" line; an error meant for the agent
// stays out of the user's way, behind the line's details.
func (m *model) queryDone(msg queryDoneMsg) tea.Cmd {
	// a query on one target can read what was typed for another, such as the
	// inventory of a scan that runs
	secrets := m.secrets()
	msg.res.JSON, msg.res.Printed = mqlshell.Hide(msg.res.JSON, secrets), mqlshell.Hide(msg.res.Printed, secrets)
	if msg.err != nil { // errors can quote what the target said
		msg.err = mqlshell.WithText(msg.err, hideSecrets(mqlshell.Hide(msg.err.Error(), secrets)))
	}
	out := msg.res.JSON
	if msg.err == nil && msg.res.Truncated > 0 {
		more := ""
		if msg.res.AtLeast {
			more = "over "
		}
		out += fmt.Sprintf("\n… cut: %s%d more bytes. Ask for fewer fields or filter with where().", more, msg.res.Truncated)
	}
	summary := mqlshell.Summarize(msg.src, msg.res, msg.err, msg.took)
	reply := out
	if msg.err == nil && !msg.silent { // cnspec's own queries read the JSON
		reply = "Summary: " + summary + "\n" + out // the agent reads what the user sees first
	}
	if a := m.agent; !msg.silent {
		ran := m.ranLine(msg.pendingQuery)
		if ran != nil {
			ran.summary = ""
		}
		switch {
		case msg.err != nil && msg.agent && ran != nil:
			// ✗ and the error under the line: the agent reads it too
			ran.summary, ran.detail, ran.status = "", scrub(msg.err.Error()), acp.ToolCallStatusFailed
		case msg.err != nil:
			a.entries = append(a.entries, chatEntry{kind: chatError, text: msg.err.Error()})
		default:
			info := &queryInfo{src: msg.src, target: msg.target, json: msg.res.JSON, printed: msg.res.Printed,
				summary: summary, took: msg.took, at: now(), byAgent: msg.byAgent}
			text := out
			if len(text) > mqlshell.DefaultMaxBytes {
				text = msg.res.Printed // the step previews it; the pane has it all
			}
			res := chatEntry{kind: chatResult, text: text, summary: summary, q: info}
			if shown := shellPrinted(msg.res.Printed); shown != "" || msg.res.Printed != "" && !isTable(out) {
				// as cnspec shell shows it: assertions, nesting, labels; a
				// flat list stays a table. The agent reads the JSON.
				res.text = msg.res.Printed
			}
			if ran != nil {
				ran.q = info
				if msg.check != "" {
					ran.summary = verdictText(msg.res.Verdict)
					break // the details have the result
				}
				if i := msg.entry + 1 - a.base; i < len(a.entries) && a.entries[i].kind == chatAsMQL {
					a.entries = slices.Insert(a.entries, i, res) // under its line, above "ask instead"
					break
				}
			}
			a.entries = append(a.entries, res)
		}
		if msg.err != nil && msg.local && needsRoot(msg.err) {
			a.entries = append(a.entries, chatEntry{kind: chatSudo, text: "this query needs root"})
		}
		a.scroll = 0
	}
	if msg.reply != nil {
		msg.reply <- queryReply{out: reply, err: msg.err, verdict: msg.res.Verdict, target: msg.target}
	}
	return nil
}

// secrets are what the user typed into secret fields in this session, for the
// connections and the scan.
func (m *model) secrets() []string {
	var out []string
	for _, c := range m.shell.conns {
		out = append(out, c.cmd.secretValues...)
	}
	if m.scan != nil {
		out = append(out, m.scan.cmd.secretValues...)
	}
	return out
}

// verdictText is a check's result in a word.
func verdictText(v mqlshell.Verdict) string {
	switch v {
	case mqlshell.Pass:
		return "passes"
	case mqlshell.Fail:
		return "fails"
	case mqlshell.Skip:
		return "skipped"
	}
	return string(v)
}

// needsRoot tells whether a query failed for want of privileges.
func needsRoot(err error) bool {
	s := strings.ToLower(err.Error())
	for _, k := range []string{"permission denied", "operation not permitted", "must be root", "requires root", "access is denied"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// note adds a line to the dock.
func (m *model) note(text string) {
	m.agent.entries = append(m.agent.entries, chatEntry{kind: chatNote, text: text})
}

// resultText is a query result as the dock shows it: a string as its text,
// lines and all; anything else as indented JSON.
// shellPrinted is cnspec shell's printout when it says more than the
// JSON: assertions with what was expected and found, and deprecation
// notices; else "".
func shellPrinted(p string) string {
	for _, l := range strings.Split(p, "\n") {
		if strings.HasPrefix(l, "[failed] ") || strings.HasPrefix(l, "[ok] ") || strings.HasPrefix(l, "deprecated: ") {
			return p
		}
	}
	return ""
}

// isTable tells whether a result shows as a table.
func isTable(s string) bool {
	var v any
	if json.Unmarshal([]byte(s), &v) != nil {
		return false
	}
	t, _ := resultTable(v, 200, 1, "")
	return t != nil
}

// printedLine styles a line of cnspec shell's printout: ✓ and ✗ for its
// [ok] and [failed].
func printedLine(l string) string {
	switch {
	case strings.HasPrefix(l, "[failed] "):
		return styleError.Render("✗ ") + styleDim.Render(strings.TrimPrefix(l, "[failed] "))
	case strings.HasPrefix(l, "[ok] "):
		return styleOK.Render("✓ ") + styleDim.Render(strings.TrimPrefix(l, "[ok] "))
	case strings.HasPrefix(l, "deprecated: "):
		return styleWarn.Render(l)
	}
	return styleDim.Render(l)
}

func resultText(s string) string {
	var str string
	if json.Unmarshal([]byte(s), &str) == nil {
		return strings.TrimRight(str, "\n")
	}
	return prettyJSON(s)
}

// prettyJSON indents a result for the dock; text that is not JSON stays.
func prettyJSON(s string) string {
	body, rest, _ := strings.Cut(s, "\n… cut:")
	var b bytes.Buffer
	if json.Indent(&b, []byte(body), "", "  ") != nil {
		return s
	}
	if rest != "" {
		return b.String() + "\n… cut:" + rest
	}
	return b.String()
}
