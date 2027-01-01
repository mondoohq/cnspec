// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

// Package ui is `cnspec agent`: pick a connector, fill in its form, and scan.
// Scans run as a child process of this binary, so a session can run several.
package ui

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-isatty"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
	"go.mondoo.com/cnspec/cli/reporter"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
)

// Colours adapt to the terminal's background, so the screens read in light
// and dark themes alike.
var (
	colorAccent = lipgloss.AdaptiveColor{Light: "#5A56E0", Dark: "#8F8CFA"}
	colorDim    = lipgloss.AdaptiveColor{Light: "#6C6C6C", Dark: "#8A8A8A"}
	colorBorder = lipgloss.AdaptiveColor{Light: "#BDBDC6", Dark: "#6A6A78"}
	colorFail   = lipgloss.AdaptiveColor{Light: "#D0103A", Dark: "#FF5F87"}
	colorPass   = lipgloss.AdaptiveColor{Light: "#00875A", Dark: "#3FD18F"}
	colorWarn   = lipgloss.AdaptiveColor{Light: "#B35900", Dark: "#FFAB40"}

	styleTitle   = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleAccent  = lipgloss.NewStyle().Foreground(colorAccent)
	styleSection = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleDim     = lipgloss.NewStyle().Foreground(colorDim)
	styleError   = lipgloss.NewStyle().Foreground(colorFail)
	styleWarn    = lipgloss.NewStyle().Foreground(colorWarn)
	styleOK      = lipgloss.NewStyle().Foreground(colorPass)
	styleBorder  = lipgloss.NewStyle().Foreground(colorBorder)
	styleBadge   = lipgloss.NewStyle().Bold(true).Padding(0, 1).
			Foreground(lipgloss.Color("#FFFFFF")).Background(lipgloss.Color("#5A56E0"))
	styleKey = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "#3A3A3A", Dark: "#D0D0D0"})
	// styleSuggest is a completion's name: plain, unlike the keys' bold
	styleSuggest = lipgloss.NewStyle().Foreground(colorText)
	styleSelect  = lipgloss.NewStyle().Bold(true).
			Foreground(lipgloss.AdaptiveColor{Light: "#1A1A1A", Dark: "#FFFFFF"}).
			Background(lipgloss.AdaptiveColor{Light: "#DCDAFF", Dark: "#3D3A7A"})

	styleMdHeading = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "#1A1A1A", Dark: "#F0F0F0"})
	styleMdMarker  = lipgloss.NewStyle().Foreground(colorAccent)
	styleMdQuote   = lipgloss.NewStyle().Foreground(colorBorder)
	styleCode      = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#A3195B", Dark: "#F78FB3"})
	styleCodeBlock = lipgloss.NewStyle().Padding(0, 1).
			Foreground(lipgloss.AdaptiveColor{Light: "#2E2E2E", Dark: "#DADADA"}).
			Background(lipgloss.AdaptiveColor{Light: "#EFEFF3", Dark: "#26262E"})
)

type screen int

const (
	screenHome   screen = iota // the chat on the chip's target (home.go)
	screenPicker               // the catalog, to connect a target (start.go)
	screenForm
	screenScan
	screenConn   // the connection menu, over the screen under it (connmenu.go)
	screenAgents // the coding agents (agents.go)
	screenOutput // what a vuln, sbom, aibom or discover run printed (runs.go)
	screenLogin  // the sign-in to Mondoo Platform (login.go)
)

// Options configure a session.
type Options struct {
	// Pick returns values found on this machine for a picker source.
	Pick func(source string) []string
	// Report opens this report (written with --output json-full) instead of
	// the connector list.
	Report string
	// Modes are the connectors each of vuln, sbom, aibom and discover
	// runs on.
	Modes map[string][]string
	// Mode is what the agent's queries wait for the user for; auto when empty.
	Mode mqlshell.Mode
}

type model struct {
	scanState
	formState
	output outputState // the output screen (runs.go)
	login  loginState  // the sign-in screen (login.go)
	// frame is the last frame drawn: taps on the key help read it
	frame  string
	opts   Options
	screen screen
	width  int
	height int
	start  *startModel
	splash bool
	// splashMinDone: the logo showed its least time
	splashMinDone bool
	shell         shellState
	// dock is the chat dock as last drawn; dockFocus gives it the keys.
	dock      dockLayout
	dockFocus bool
	// askFocus is where the focus was before an ask took it.
	askFocus *bool
	// closing is set once the agent asked to close cnspec.
	closing bool
	// scans are the scans finished in this session (session.go);
	// shownScan is the one whose results were opened last; report holds
	// the results of a --report file, as scan reportID, never a session
	// scan: nothing scans it again.
	scans     []sessionScan
	shownScan int
	report    *sessionScan
	// cmenu is the connection menu; chip is home's chip as drawn, and
	// pickerFrom the screen the catalog was opened from.
	cmenu connMenu
	chip  hit
	// home's focus: the input, the quick actions (quick is the one
	// highlighted) or the chip; quickActs are the actions home shows
	homeFocus  homeFocus
	quick      int
	quickActs  []string
	pickerFrom screen
	// shown is the screen of the last frame: leaving home collapses the
	// chat to its size on the other screens.
	shown screen
	// agents is the agents panel; detect looks for agents (tests replace it).
	agents agentsState
	detect func() []agent.Found
	agent  *agentUI
}

// scanState is the running or last scan.
type scanState struct {
	scanSeq int // numbers the scans' chat entries
	// startScan runs a scan; tests replace it.
	startScan func(command) (*scanRun, error)
	scan      *scanRun
	spinner   spinner.Model
	done      *scanDoneMsg
	// crumbs is the breadcrumb of the screen on show, for a tap.
	crumbs []string
	// scanStop is the scan screen's buttons, as drawn.
	scanStop []hit
	// quitAsked is set by ctrl+c while a scan runs: a second one quits.
	quitAsked bool
	// quitArmed is when a ctrl+c that stopped nothing asked for a second
	// one to quit; zero when none did. clock is time.Now but in tests.
	quitArmed time.Time
	// details is the open details pane (details.go), paneFocus whether it
	// has the keys, detailFrac its share of the width once dragged.
	details   *detailPane
	paneFocus bool
	// flash is a confirmation the footer shows for a moment ("copied the
	// MQL"); it never enters the transcript. flashes counts them, so only
	// the last one's timer clears it.
	flash      string
	flashes    int
	detailFrac float64
	// copyText puts text on the clipboard; tests replace it
	copyText func(string)
	clock    func() time.Time
	// agentRun is set while a run the agent proposed runs: the agent
	// hears when it ends.
	agentRun bool
}

// formState is the open connector form.
type formState struct {
	form *formModel
	// formView is the form's modal as last drawn, for hit testing.
	formView formView
	formFrom screen // the screen under the form
	// draft is a form the user edited and left with esc: opening that
	// connector's form again brings it back. Its secrets stay in memory.
	draft *formModel
	// drag is the splitter being dragged ("details", "side" or "dock"),
	// or ""; dockFrac is the expanded dock's share of the height the user
	// dragged it to; press is the last press on a splitter, for a
	// double-click
	drag     string
	dockFrac float64
	press    splitPress
	// agentForm is set while the form open is one an agent opened.
	agentForm bool
	// proposal is why the agent proposed the open form; "" when the user
	// opened it.
	proposal string
}

// closeNowMsg closes cnspec when the agent's turn does not end in time
// after it asked to close.
type closeNowMsg struct{}

type scanStartedMsg struct {
	run *scanRun
	err error
}

// Catalog is every connector: the embedded metadata, with installed
// providers layered over it so their newer flags win.
func Catalog() []forms.Connector {
	var installed []*plugin.Provider
	if active, err := providers.ListActive(); err == nil {
		for _, p := range active {
			if p.Provider != nil && p.Name != "mock" && p.Name != "recording" {
				installed = append(installed, p.Provider)
			}
		}
	}
	return forms.Catalog(forms.Embedded(), installed)
}

func newModel(catalog []forms.Connector, opts Options) *model {
	m := &model{opts: opts, start: newStart(catalog), scanState: scanState{spinner: spinner.New(spinner.WithSpinner(spinner.Spinner{Frames: spinner.Dot.Frames, FPS: time.Second / 4})), startScan: startScan}}
	m.agent = newAgentUI(nil, catalog, "") // the dock, with MQL until an agent is found
	m.agent.live = m.liveScan
	m.addLocal(catalog) // this computer, as cnspec shell does
	m.syncSession()
	m.dockFocus = true // home: the chat
	return m
}

// Run starts the launcher and blocks until the user quits.
func Run(opts Options) error {
	go mqlshell.Warm() // the first query typed need not wait for the schemas
	if opts.Pick != nil {
		pk := newPicks(opts.Pick)
		pk.warm()
		opts.Pick = pk.get
	}
	catalog := Catalog()
	m := newModel(catalog, opts)
	self, _ := os.Executable()
	found, hints := findAgents()
	if self == "" {
		found = nil // the agent's tools run this binary
	}
	m.setAgent(newAgentUI(found, catalog, self))
	m.agent.llmHints = hints
	m.splash = showSplash(opts, isatty.IsTerminal(os.Stdout.Fd()))
	if opts.Report != "" {
		coll, err := reporter.LoadCollectionFile(opts.Report)
		if err != nil {
			return err
		}
		_ = m.openScan(m.keepReport(coll, filepath.Base(opts.Report)))
	}
	defer m.stopScan()
	defer m.closeShell()
	defer m.agent.close()
	// Mouse capture takes over drag selection; most terminals still select
	// text with shift (or option) held.
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	m.agent.host.mu.Lock()
	m.agent.host.send = p.Send
	m.agent.host.mu.Unlock()
	// a closed terminal or a kill quits like ctrl+c, so the deferred
	// clean-up removes the temporary directories and stops the children
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGHUP, syscall.SIGTERM)
	defer signal.Stop(sig)
	go func() {
		if _, ok := <-sig; ok {
			p.Quit()
		}
	}()
	_, err := p.Run()
	return err
}

// setAgent offers the agent on home and in the results.
func (m *model) setAgent(a *agentUI) {
	m.agent = a
	a.live = m.liveScan
	if a.host != nil {
		a.host.cmu.Lock()
		a.host.modes = m.opts.Modes
		a.host.cmu.Unlock()
	}
}

func (m *model) Init() tea.Cmd {
	connect := m.connectLocal() // ready for the first query
	if m.splash {
		return tea.Batch(splashTimer(), connect)
	}
	return connect
}

// scanning tells whether a scan runs.
func (m *model) scanning() bool { return m.scan != nil && m.done == nil }

func (m *model) stopScan() {
	if m.scan != nil {
		m.scan.close()
		m.scan = nil
	}
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m.settle() // a screen changed outside Update, e.g. by a test or Run
	cmd := m.update(msg)
	m.settle()
	return m, cmd
}

// settle keeps what must hold after every message, whichever path got
// there: the sign-in token lives only while its screen shows, and asks die
// with the session or conversation they belong to.
func (m *model) settle() {
	if m.screen != screenLogin && m.login.token.Value() != "" {
		m.login.token.SetValue("")
	}
	a := m.agent
	a.trim()
	if a.dropAll || a.dropAgent {
		all := a.dropAll
		a.dropAll, a.dropAgent = false, false
		m.dropAsks(true)
		if all {
			m.dropAsks(false)
		}
	}
	// an ask brings the dock forward, its keys in the key help; once
	// answered, the focus goes back where it was
	// home is the chat: it has the focus there; leaving home leaves the
	// chat at its size on the other screens
	if m.screen != m.shown {
		if m.shown == screenHome && m.screen != screenConn {
			a.expanded = false
			m.dockFocus = false // the screen over home has the focus
		}
		if m.screen == screenHome {
			m.dockFocus = true
		}
		m.shown = m.screen
	}
	if m.screen == screenHome && m.askFocus == nil {
		m.dockFocus = true
	}
	switch asking := a.asking() != nil && m.dockShown(); {
	case asking && m.askFocus == nil:
		prev := m.dockFocus
		m.askFocus, m.dockFocus = &prev, true
	case asking:
		m.dockFocus = true
	case m.askFocus != nil:
		m.dockFocus, m.askFocus = *m.askFocus, nil
	}
}

func (m *model) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if m.width != 0 {
			m.splash = false // a resize skips the logo; the first size is no resize
		}
		m.width, m.height = msg.Width, msg.Height
		m.sizeFlags()
		m.start.setSize(msg.Width, msg.Height)
		return nil
	case tea.MouseMsg:
		if m.splitMouse(msg) {
			return nil
		}
		return m.mouse(msg)
	case cancelFormMsg:
		if m.screen == screenForm {
			m.draft = nil // Cancel throws the values away
			return m.closeForm()
		}
		return nil
	case closeRequestMsg:
		if err := m.busyUser(); err != nil {
			msg.reply <- err
			return nil
		}
		msg.reply <- nil
		m.closing = true
		text := "the agent closes cnspec"
		if r := strings.TrimSpace(agent.Clean(msg.reason)); r != "" {
			text += ": " + r
		}
		m.agent.entries = append(m.agent.entries, chatEntry{kind: chatNote, text: text})
		return tea.Tick(15*time.Second, func(time.Time) tea.Msg { return closeNowMsg{} })
	case connectMsg:
		c := m.setTarget(msg.cmd)
		var note tea.Cmd
		if m.screen == screenForm {
			m.screen = m.formFrom
			m.proposal = ""
			if m.agentForm {
				m.agentForm = false
				note = m.agent.notify("The user connected to " + targetLabel(msg.cmd) + "; query it with the query tool.")
			}
		}
		return tea.Batch(note, m.openTarget(c))
	case cliDoneMsg:
		return m.cliDone(msg)
	case policiesMsg:
		m.policiesDone(msg)
		return nil
	case queryRequestMsg:
		return m.query(pendingQuery{agent: !msg.silent, silent: msg.silent || msg.quiet, src: msg.mql, asset: msg.asset, conn: msg.conn, check: msg.check, reply: msg.reply})
	case exportMsg:
		m.export(msg.format)
		return nil
	case noteMsg:
		m.note(string(msg))
		return nil
	case exportDoneMsg:
		if msg.err != nil {
			m.note("the export did not work: " + msg.err.Error())
		} else {
			return m.flashNote("wrote " + msg.name)
		}
		return nil
	case approveMsg:
		return m.approve(msg)
	case shellReadyMsg:
		cmd := m.shellReady(msg)
		m.splashSettled()
		return cmd
	case queryDoneMsg:
		return m.queryDone(msg)
	case openScanMsg:
		if err := m.openScan(msg.id); err != nil {
			m.note(err.Error())
		}
		return nil
	case showRequestMsg:
		msg.reply <- m.addFinding(msg.view)
		return nil
	case agentFormMsg:
		form := msg.openFormMsg
		m.agent.offer(offer{kind: "form", label: "Open the " + titleOf(form.conn) + " form the agent proposed",
			open: func(*model) tea.Cmd { return func() tea.Msg { return form } }})
		return nil
	case agentScanMsg:
		m.agent.offer(offer{kind: "scan", label: "Scan the current target, as the agent proposed",
			open: func(m *model) tea.Cmd {
				c := m.shell.active
				if c == nil {
					m.note("connect a target first: ctrl+k or /connect")
					return nil
				}
				m.agentForm = true // the agent hears that it started
				return m.scanConn(c)
			}})
		return nil
	case readFileMsg:
		m.allowRead(msg)
		return nil
	case askUserMsg:
		m.askUser(msg.q)
		msg.reply <- nil
		return nil
	case saveCoverageMsg:
		msg.reply <- m.saveCoverage(msg.file)
		return nil
	case savePolicyMsg:
		return m.savePolicy(msg.req, true, func(err error) { msg.reply <- err })
	case policyAskMsg:
		return m.askSave(msg)
	case policyMsg:
		return m.policyMade(msg)
	case draftMsg:
		msg.reply <- nil
		return m.addDraft(msg.draft)
	case shippedMsg:
		msg.reply <- nil
		return m.addShipped(msg.checks)
	case dropMsg:
		cmd, err := m.dropDrafts(msg.titles)
		msg.reply <- err
		return cmd
	case closeNowMsg:
		return m.closeNow()
	case splashDoneMsg:
		m.splash = false
		return nil
	case quitDisarmMsg:
		return nil // the redraw drops the hint once its time passed
	case splashMinMsg:
		m.splashMinDone = true
		m.splashSettled()
		return nil
	case openFormMsg:
		if d := m.draft; d != nil && d.conn.Name == msg.conn.Name && len(msg.values) == 0 && !msg.byAgent &&
			(msg.mode == "connect" || d.mode == msg.mode) {
			m.form, m.draft = d, nil // the draft the user left with esc
		} else {
			m.form = newForm(msg.conn, m.opts.Pick)
			m.form.prefill(msg.values)
			if msg.mode != "connect" {
				m.form.mode = msg.mode
			}
			m.form.bundles = msg.bundles
			m.form.connectFirst = msg.connect
			m.form.focusStart()
		}
		m.form.proposed = msg.byAgent
		m.proposal, m.agentForm = msg.reason, msg.byAgent
		if msg.reason == "" && msg.byAgent {
			m.proposal = "proposed in the chat"
		}
		switch m.screen {
		case screenHome, screenPicker:
			m.formFrom = m.screen
		case screenConn:
			m.formFrom = m.cmenu.from
		}
		m.screen = screenForm
		if small(m.frameSize()) {
			m.agent.expanded, m.dockFocus = false, false // the full-screen chat would hide the form
		}
		// A form opened with values, by an agent or a command, is ready:
		// it opens on Connect. One picked in the catalog starts where
		// focusStart put it, on the first field it still needs.
		if msg.connect && (msg.byAgent || len(msg.values) > 0) {
			m.form.focus(m.form.connectButton())
		}
		return nil
	case completeTickMsg:
		return m.completeTick(msg)
	case completeMsg:
		m.completed(msg)
		return nil
	case disconnectMsg:
		m.disconnected(msg.conn)
		return nil
	case openTargetMsg:
		return m.openTarget(msg.conn)
	case pickedMsg:
		return m.picked(msg)
	case detailsMsg:
		if c := msg.conn; c.session != nil && c.session.Current() == msg.asset {
			c.details = msg.details
		}
		return nil
	case flashDoneMsg:
		if int(msg) == m.flashes {
			m.flash = ""
		}
		return nil
	case agentReadyMsg:
		return m.agent.ready(msg)
	case agentEventMsg:
		if msg.session != m.agent.session {
			return nil // a session that ended, e.g. its last TurnDone
		}
		cmd := m.agent.event(msg.ev)
		if !m.agent.busy {
			if m.closing {
				return m.closeNow()
			}
			return tea.Batch(cmd, m.agent.flush())
		}
		return cmd
	case tea.KeyMsg:
		if msg.String() != "ctrl+c" {
			m.quitAsked = false // any other key keeps the scan
			m.quitArmed = time.Time{}
		}
		if m.splash && msg.String() != "ctrl+c" {
			m.splash = false // any key skips the logo
			return nil
		}
		if m.agent.asking() != nil && m.dockShown() && msg.String() != "ctrl+c" {
			return m.askKey(msg) // an ask takes every key until it is answered
		}
		if m.resizeKey(msg.String()) {
			return nil
		}
		if cmd, ok := m.stepKey(msg); ok {
			return cmd
		}
		if cmd, ok := m.homeNavKey(msg); ok {
			return cmd
		}
		if msg.String() == "esc" && m.dockFocus && m.dockShown() && m.agent.busy && m.agent.session != nil {
			m.interrupt() // esc stops the agent's answer, as in Claude Code
			return nil
		}
		if msg.String() == "esc" { // one level back, wherever that is
			if b := m.back(); b.do != nil {
				return b.do()
			}
			return nil
		}
		if msg.String() == "ctrl+r" && m.screen == screenHome && strings.TrimSpace(m.agent.input) == "" {
			return m.resumeScreen()
		}
		if msg.String() == "ctrl+k" && m.screen != screenConn && m.screen != screenForm && m.screen != screenLogin {
			return m.openConnMenu() // the connection menu, from every screen
		}
		if msg.String() == "ctrl+c" {
			return m.ctrlC()
		}
		if m.dockShown() {
			if cmd, ok := m.dockKey(msg); ok {
				return cmd
			}
		}
		if cmd, ok := m.letterKey(msg); ok {
			return cmd
		}
	case startScanMsg, scanStartedMsg, scanProgressMsg, scanLineMsg, scanDoneMsg, spinner.TickMsg:
		return m.scanMsg(msg)
	}

	return m.screenMsg(msg)
}

// headerMouse handles a tap on the header: the chip, the crumbs, and ‹ Back
// on a small screen. It comes before anything else, so a pane, a menu or
// the dock never takes the header's taps.
func (m *model) headerMouse(msg tea.MouseMsg) (tea.Cmd, bool) {
	if !isClick(msg) || m.screen == screenConn {
		return nil, false // the target menu draws its own header
	}
	if msg.Y == m.chip.y && msg.X >= m.chip.x0 && msg.X < m.chip.x1 {
		return m.openConnMenu(), true
	}
	if msg.Y == 0 && onHeaderBack(msg.X) && small(m.frameSize()) && m.screen != screenForm && m.screen != screenHome {
		if b := m.back(); b.do != nil { // ‹ Back in a small screen's header
			return b.do(), true
		}
	}
	if m.screen != screenForm && m.screen != screenHome {
		crumbs := m.crumbs
		if m.screen == screenPicker {
			crumbs = []string{homeCrumb, m.start.viewTitle()}
		}
		if i := crumbAt(m.frame, crumbs, msg.X, msg.Y); i >= 0 {
			return m.crumbTap(i), true
		}
	}
	return nil, false
}

// mouse handles a tap or the wheel: on the header, the key help, the
// pane, the dock, then the screen.
func (m *model) mouse(msg tea.MouseMsg) tea.Cmd {
	if m.splash || msg.Action != tea.MouseActionPress {
		return nil // only clicks and the wheel do something
	}
	if m.frame == "" {
		m.View()
	}
	if cmd, ok := m.headerMouse(msg); ok { // the header first, whatever lies open
		return cmd
	}
	if isClick(msg) && footerShown(m.height) {
		if k, ok := footerTap(m.frame, msg); ok {
			return m.update(k)
		}
	}
	if p := m.details; m.paneShown() && (!m.paneSplit() || msg.X >= p.x0 && msg.Y >= p.y0) {
		return m.detailsMouse(msg)
	}
	if m.details != nil && isClick(msg) {
		m.paneFocus = false // a tap on the chat
	}
	if m.screen == screenConn {
		if isClick(msg) && msg.Y == 0 && onHeaderBack(msg.X) && small(m.frameSize()) {
			m.closeConnMenu()
			return nil
		}
		return m.connMenuMouse(msg)
	}
	if m.dockShown() {
		if msg.Y >= m.dock.y && msg.Y < m.dock.y+m.dock.h {
			return m.dockMouse(msg)
		}
		if m.agent.expanded && small(m.frameSize()) {
			return nil // the dock covers the screen
		}
		if isClick(msg) {
			m.dockFocus = false
		}
	}
	switch m.screen {
	case screenPicker:
		return m.start.mouse(msg)
	case screenForm:
		return m.form.mouse(msg, m.formView)
	case screenAgents:
		return m.agentsMouse(msg)
	case screenOutput:
		m.outputMouse(msg)
	case screenLogin:
		return m.loginMouse(msg)
	case screenScan:
		if h, ok := hitAt(m.scanStop, msg.X, msg.Y); ok && isClick(msg) {
			switch {
			case h.act == "stop" && m.scanning():
				m.scan.cancel()
			case h.act == "results":
				return m.resultsKey()
			case h.act == "scan-again":
				return m.scanKey()
			}
		}
	}
	return nil
}

// scanMsg handles a scan's start, progress and end.
func (m *model) scanMsg(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case startScanMsg:
		if m.scanning() && !msg.replace {
			return m.replaceScan(msg.cmd) // never stop a scan without asking
		}
		if m.screen == screenForm {
			m.form.err = "starting…"
			m.draft = nil
		}
		m.agentRun = m.agentForm
		start := func() tea.Msg { // loading a provider can take a moment
			run, err := m.startScan(msg.cmd)
			return scanStartedMsg{run, err}
		}
		if m.agentForm {
			m.agentForm = false
			m.setTarget(msg.cmd)
			read := "A message tells you when it is done; then read it with findings."
			if modeOf(msg.cmd) != "scan" {
				read = "A message tells you when it is done; then read what it printed with findings action output."
			}
			note := m.agent.notify("The user started cnspec " + strings.Join(redact(msg.cmd.argv()), " ") + ". " + read)
			return tea.Batch(note, start)
		}
		m.setTarget(msg.cmd)
		return start
	case scanStartedMsg:
		if msg.err != nil {
			msg.err = errors.New(clean(noUserinfo(mqlshell.Hide(msg.err.Error(), m.secrets()))))
			if m.screen == screenForm {
				m.form.err = msg.err.Error()
			} else {
				m.note("the scan did not start: " + msg.err.Error())
			}
			return nil
		}
		if m.form != nil {
			m.form.err = ""
		}
		m.stopScan() // one scan at a time
		m.scan, m.done = msg.run, nil
		// the scan runs in the chat; Details › opens its progress screen
		if m.screen != screenScan {
			m.goHome()
		}
		if m.details != nil && !m.paneSplit() {
			m.closeDetails() // the chat shows the scan, not the pane over it
		}
		m.scanEntryStart(msg.run)
		msg.run.conn = m.connTo(msg.run.cmd)
		m.syncSession()
		m.agent.host.setScanning(true)
		return tea.Batch(msg.run.wait(), m.spinner.Tick)
	case scanProgressMsg:
		if m.scan != nil && msg.run == m.scan && m.done == nil {
			return m.scan.wait()
		}
		return nil
	case scanLineMsg:
		if m.scan != nil && msg.run == m.scan {
			m.scan.add(msg.line)
			return m.scan.wait()
		}
		return nil
	case scanDoneMsg:
		if msg.run != nil && msg.run != m.scan {
			return nil // a scan that was replaced: its results are gone
		}
		m.done = &msg
		m.agent.host.setScanning(false)
		if m.scan != nil && modeOf(m.scan.cmd) != "scan" {
			out := m.scan.out.String()
			if strings.TrimSpace(out) == "" && len(m.scan.lines) > 0 {
				// e.g. vuln without a sign-in: the log says why
				out = "cnspec printed no result. The end of its log:\n" + scrubLines(strings.Join(m.scan.lines, "\n"))
			}
			m.scan.removeFiles()
			id := m.addRun(m.scan.cmd, out)
			n := strings.Count(strings.TrimRight(out, "\n"), "\n") + 1
			m.scanEntryDone(m.scan, msg.err == nil || out != "", fmt.Sprintf("output of %s · %d %s", modes[modeOf(m.scan.cmd)].title, n, plural(n, "line", "lines")), id)
			var told tea.Cmd
			if m.agentRun {
				m.agentRun = false
				told = m.agent.notify(fmt.Sprintf("The %s run finished as run %d (%d bytes of output). Read it with findings action output.", modeOf(m.scan.cmd), id, len(out)))
			}
			switch m.screen {
			case screenScan:
				m.openOutput(id)
			case screenHome: // its line in the chat opens it
			default:
				m.finished(id)
			}
			return told
		}
		// cnspec exits non-zero when checks fail, so a report is shown
		// whenever one was written.
		coll, err := msg.coll, msg.loadErr
		var told tea.Cmd
		if coll == nil && err == nil {
			err = errors.New("no report")
		}
		if m.scan != nil {
			m.scan.removeFiles() // the results live in memory from here
		}
		if err != nil && m.scan != nil {
			why := err.Error()
			if msg.err != nil {
				why = msg.err.Error()
			}
			m.scanEntryDone(m.scan, false, "Scan failed: "+scrub(why), 0)
		}
		if err == nil && m.scan != nil {
			id := m.keep(m.scan.cmd, agent.Scan{Report: coll}, coll.SizeVT())
			m.scan.id = id
			m.scanEntryDone(m.scan, true, scanSummary(targetLabel(m.scan.cmd), agent.Scan{Report: coll}), id)
			info := summarizeScan(coll, time.Since(m.scan.started))
			if e := m.scanEntry(m.scan.entry); e != nil {
				e.scan = &info
			}
			told = m.tellScan(id, targetLabel(m.scan.cmd), info)
			m.shownScan = id
			m.agent.host.setReport(coll)
			switch m.screen {
			case screenScan:
				_ = m.openScan(id)
			case screenHome: // its step in the chat opens them; ctrl+r too
			default:
				m.finished(id) // the user went elsewhere
			}
		}
		if m.agentRun {
			m.agentRun = false
			if err != nil {
				return m.agent.notify("The scan ended without results.")
			}
		}
		return told
	case spinner.TickMsg:
		if !m.scanning() {
			return nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return cmd
	}
	return nil
}

// screenMsg hands a message no one else took to the screen showing.
func (m *model) screenMsg(msg tea.Msg) tea.Cmd {
	switch m.screen {
	case screenForm:
		return m.form.Update(msg)
	case screenConn:
		if k, ok := msg.(tea.KeyMsg); ok {
			return m.connMenuKey(k)
		}
		return nil
	case screenPicker:
		return m.start.Update(msg)
	case screenAgents:
		if k, ok := msg.(tea.KeyMsg); ok {
			return m.agentsKey(k)
		}
		return nil
	case screenOutput:
		if k, ok := msg.(tea.KeyMsg); ok {
			return m.outputKey(k)
		}
		return nil
	case screenLogin:
		if k, ok := msg.(tea.KeyMsg); ok {
			return m.loginKey(k)
		}
		return nil
	}
	return nil
}

// busyUser says why the agent may not close cnspec now: the user is
// editing a form, signing in, or a scan runs.
func (m *model) busyUser() error {
	switch {
	case m.screen == screenForm && m.form.dirty():
		return fmt.Errorf("the user is editing the %s scan form; cnspec stays open", m.form.conn.Name)
	case m.screen == screenLogin:
		return fmt.Errorf("the user is signing in; cnspec stays open")
	case m.scanning():
		return fmt.Errorf("a scan runs; cnspec stays open")
	}
	return nil
}

// ctrlC stops what runs, or quits: the agent's answer first, whatever
// has the focus, then a start the dock waits for; otherwise it quits,
// asking first when something would be lost.
func (m *model) ctrlC() tea.Cmd {
	a := m.agent
	now := m.now()
	armed := !m.quitArmed.IsZero() && now.Sub(m.quitArmed) < quitWindow
	m.quitArmed = time.Time{}
	switch {
	case m.quitAsked: // the quit question shows: a second ctrl+c quits
		return m.quit()
	case a.busy && a.session != nil:
		m.interrupt()
		return nil
	case m.dockFocus && m.dockShown() && a.stopStart():
		return nil // never a stuck "starting…"
	case m.screen == screenScan && m.scanning():
		m.scan.cancel() // stop the scan on screen; it shows what it got to
		return nil
	case strings.TrimSpace(a.input) != "":
		a.remember(strings.TrimSpace(a.input)) // ↑ brings it back
		a.input = ""
		return nil
	case armed:
		return m.quit()
	}
	m.quitArmed = now
	return tea.Tick(quitWindow, func(time.Time) tea.Msg { return quitDisarmMsg{} })
}

// quitWindow is how long a ctrl+c that stopped nothing waits for a second
// one to quit.
const quitWindow = 2 * time.Second

// quitDisarmMsg redraws once the quit window passed.
type quitDisarmMsg struct{}

func (m *model) now() time.Time {
	if m.clock != nil {
		return m.clock()
	}
	return time.Now()
}

// interrupt stops the agent's answer, keeping the session and what the
// user typed.
func (m *model) interrupt() {
	a := m.agent
	a.session.Cancel()
	m.note("Interrupted · what should cnspec do instead?")
}

// closeNow closes cnspec as the agent asked, unless the user started
// something meanwhile.
func (m *model) closeNow() tea.Cmd {
	if !m.closing {
		return nil
	}
	if err := m.busyUser(); err != nil {
		m.closing = false
		m.note(err.Error())
		return nil
	}
	return tea.Quit
}

// closeForm leaves the form for the screen under it; a conversation that
// proposed it is still in the dock.
func (m *model) closeForm() tea.Cmd {
	m.screen = m.formFrom
	m.proposal = ""
	if m.agentForm {
		m.agentForm = false
		return m.agent.notify("The user cancelled the " + m.form.conn.Name + " scan form; nothing was scanned.")
	}
	return nil
}

// dockKey handles the keys of the dock and those that move to and from it;
// it reports whether it used the key.
func (m *model) dockKey(k tea.KeyMsg) (tea.Cmd, bool) {
	a := m.agent
	switch k.String() {
	case "ctrl+e":
		if m.dockFocus && a.cursor() < len([]rune(a.input)) {
			a.in.cur = len([]rune(a.input)) // in the input, ctrl+e goes to its end first
			return nil, true
		}
		m.toggleDock()
		return nil, true
	case "ctrl+o": // opens what the agent offers
		if len(a.offers) > 0 {
			return m.takeOffer(0), true
		}
		return nil, true
	case "tab", "shift+tab":
		if k.String() == "tab" && (m.menuOpen() || m.suggestOpen()) {
			return m.updateDock(k), true // completes the command or the MQL
		}
		return nil, m.cycleFocus()
	}
	if m.dockFocus {
		return m.updateDock(k), true
	}
	return nil, false
}

// cycleFocus moves the focus between the screen and the dock, on the
// screens with one pane; it reports whether it moved it.
func (m *model) cycleFocus() bool {
	if m.screen != screenScan && m.screen != screenOutput {
		return false
	}
	m.dockFocus = !m.dockFocus
	return true
}

func (m *model) View() string {
	view := m.view()
	if !m.quitArmed.IsZero() && m.now().Sub(m.quitArmed) < quitWindow {
		// the footer, the last line, says how to quit
		if i := strings.LastIndex(view, "\n"); i >= 0 {
			view = view[:i+1] + styleDim.Render(" Press ctrl+c again to quit")
		}
	} else if m.flash != "" && footerShown(m.height) && !m.splash {
		// a confirmation, for a moment, in the footer
		if i := strings.LastIndex(view, "\n"); i >= 0 {
			view = view[:i+1] + styleDim.Render(ansi.Truncate(" "+m.flash, m.width, "…"))
		}
	}
	m.frame = safeFrame(view)
	return m.frame
}

func (m *model) view() string {
	if m.splash {
		return splashView(m.width, m.height, m.splashStatus())
	}
	m.chip = hit{y: -1}
	m.quickActs = nil // home's empty state sets them when it shows
	var view string
	switch m.screen {
	case screenHome:
		view = m.homeView()
	case screenPicker:
		view = m.pickerView()
	case screenConn:
		view = m.connMenuView()
	case screenForm:
		view = m.formScreen()
	case screenScan:
		view = m.scanScreen()
	case screenAgents:
		view = m.agentsScreen()
	case screenOutput:
		view = m.outputScreen()
	case screenLogin:
		view = m.loginScreen()
	default:
		view = m.homeView()
	}
	if m.screen != screenHome && m.screen != screenConn && m.screen != screenForm { // a form's screen below has it
		view = m.chipOver(view) // the same header on every screen
	}
	if m.paneShown() && !m.paneSplit() { // the pane covers the screen
		w, h := m.frameSize()
		m.chip = hit{y: -1}
		m.details.x0, m.details.y0 = 0, 0
		view = strings.Join(m.detailsView(w, h, true), "\n")
	}
	return view
}

// pickerView is the catalog, the whole screen: a step on the way to a
// target's form, without the chat.
func (m *model) pickerView() string {
	w, h := m.frameSize()
	m.sizeFlags()
	m.start.esc, m.start.resume = m.escHelp(), nil
	m.start.setSize(w, h)
	m.crumbs = []string{homeCrumb, m.start.viewTitle()}
	return strings.Join(fit(strings.Split(m.start.View(), "\n"), w, h), "\n")
}

// sizeFlags tells the screens how small the terminal is.
func (m *model) sizeFlags() {
	w, h := m.frameSize()
	m.start.compact, m.start.tall, m.start.footer = small(w, h), tall(w, h), footerShown(h)
}

// redact shortens the temporary paths the launcher adds; the inventory file
// holds credentials.
func redact(argv []string) []string {
	out := append([]string{}, argv...)
	for i := range out {
		out[i] = noUserinfo(out[i]) // in a field that is no secret, such as mongodb --host
		switch {
		case i > 0 && out[i-1] == "--inventory-file":
			out[i] = "<inventory>"
		case strings.HasPrefix(out[i], "json-full,file="):
			out[i] = "json-full"
		}
	}
	return out
}
