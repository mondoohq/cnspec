// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package ui is `cnspec ui`: pick a connector, fill in its form, and scan.
// Scans run as a child process of this binary, so a session can run several.
package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/cli/reporter"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
)

var (
	styleTitle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#7571F9"))
	styleAccent  = lipgloss.NewStyle().Foreground(lipgloss.Color("#7571F9"))
	styleSection = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("245"))
	styleDim     = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	styleError   = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF4672"))
	styleOK      = lipgloss.NewStyle().Foreground(lipgloss.Color("#04B575"))
	stylePane    = lipgloss.NewStyle().Padding(1, 2)
)

type screen int

const (
	screenList screen = iota
	screenForm
	screenScan
	screenResults
)

// Options configure a session.
type Options struct {
	// Pick returns values found on this machine for a picker source.
	Pick func(source string) []string
	// Report opens this report (written with --output json-full) instead of
	// the connector list.
	Report string
}

type model struct {
	opts    Options
	screen  screen
	width   int
	height  int
	list    list.Model
	form    *formModel
	scan    *scanRun
	spinner spinner.Model
	done    *scanDoneMsg
	results *resultsModel
}

type scanStartedMsg struct {
	run *scanRun
	err error
}

type connectorItem struct{ forms.Connector }

func (i connectorItem) Title() string { return i.Name }
func (i connectorItem) Description() string {
	return i.Category + " · " + strings.TrimPrefix(strings.TrimPrefix(i.Short, "an "), "a ")
}

func (i connectorItem) FilterValue() string {
	return i.Name + " " + strings.Join(i.Aliases, " ") + " " + i.Short + " " + i.Category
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
	items := make([]list.Item, len(catalog))
	for i, c := range catalog {
		items[i] = connectorItem{c}
	}
	l := list.New(items, list.NewDefaultDelegate(), 0, 0)
	l.Title = "cnspec · pick what to scan"
	l.Styles.Title = styleTitle
	return &model{opts: opts, list: l, spinner: spinner.New(spinner.WithSpinner(spinner.Dot))}
}

// Run starts the launcher and blocks until the user quits.
func Run(opts Options) error {
	m := newModel(Catalog(), opts)
	if opts.Report != "" {
		coll, err := reporter.LoadCollectionFile(opts.Report)
		if err != nil {
			return err
		}
		m.showResults(coll)
	}
	defer m.stopScan()
	_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	return err
}

func (m *model) Init() tea.Cmd { return nil }

func (m *model) showResults(c *policy.ReportCollection) {
	m.results = newResults(c)
	m.results.setSize(m.width-4, m.height-2)
	m.screen = screenResults
}

func (m *model) stopScan() {
	if m.scan != nil {
		m.scan.close()
		m.scan = nil
	}
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.list.SetSize(msg.Width-4, msg.Height-2)
		if m.results != nil {
			m.results.setSize(msg.Width-4, msg.Height-2)
		}
		return m, nil
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			if m.screen == screenScan && m.done == nil {
				m.scan.cancel() // interrupt the scan, then show what it got to
				return m, nil
			}
			return m, tea.Quit
		}
	case startScanMsg:
		m.form.err = "starting…"
		return m, func() tea.Msg { // loading a provider can take a moment
			run, err := startScan(msg.cmd)
			return scanStartedMsg{run, err}
		}
	case scanStartedMsg:
		if msg.err != nil {
			m.form.err = msg.err.Error()
			return m, nil
		}
		m.form.err = ""
		m.scan, m.done, m.results, m.screen = msg.run, nil, nil, screenScan
		return m, tea.Batch(msg.run.wait(), m.spinner.Tick)
	case scanLineMsg:
		if m.scan != nil {
			m.scan.add(string(msg))
			return m, m.scan.wait()
		}
		return m, nil
	case scanDoneMsg:
		m.done = &msg
		// cnspec exits non-zero when checks fail, so a report is shown
		// whenever one was written.
		if coll, err := reporter.LoadCollectionFile(msg.report); err == nil {
			m.showResults(coll)
		}
		return m, nil
	case spinner.TickMsg:
		if m.screen != screenScan || m.done != nil {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	}

	switch m.screen {
	case screenForm:
		if k, ok := msg.(tea.KeyMsg); ok && k.String() == "esc" {
			m.screen = screenList
			return m, nil
		}
		return m, m.form.Update(msg)
	case screenResults:
		if k, ok := msg.(tea.KeyMsg); ok {
			switch k.String() {
			case "q":
				return m, tea.Quit
			case "n":
				m.stopScan()
				m.screen = screenList
				return m, nil
			case "o":
				if m.scan != nil {
					m.screen = screenScan
					return m, nil
				}
			}
		}
		return m, m.results.Update(msg)
	case screenScan:
		if k, ok := msg.(tea.KeyMsg); ok && m.done != nil {
			switch k.String() {
			case "q":
				return m, tea.Quit
			case "esc", "n":
				m.stopScan()
				m.screen = screenList
			case "e":
				m.stopScan()
				m.screen = screenForm
			case "r":
				if m.results != nil {
					m.screen = screenResults
				}
			}
		}
		return m, nil
	}

	if k, ok := msg.(tea.KeyMsg); ok && m.list.FilterState() != list.Filtering {
		switch k.String() {
		case "enter":
			if it, ok := m.list.SelectedItem().(connectorItem); ok {
				m.form = newForm(it.Connector, m.opts.Pick)
				m.screen = screenForm
			}
			return m, nil
		case "q":
			return m, tea.Quit
		}
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m *model) View() string {
	switch m.screen {
	case screenForm:
		return stylePane.Render(m.form.View(m.width-4) + "\n" +
			styleDim.Render("↑/↓ move · ←/→ choose · space toggle · ctrl+r scan · esc back"))
	case screenScan:
		return stylePane.Render(m.scanView())
	case screenResults:
		help := "n new scan · q quit"
		if m.scan != nil {
			help = "o scan output · " + help
		}
		return stylePane.Render(m.results.View() + "\n" + styleDim.Render(help))
	}
	return stylePane.Render(m.list.View())
}

func (m *model) scanView() string {
	var b strings.Builder
	b.WriteString(styleTitle.Render("cnspec "+strings.Join(redact(m.scan.argv), " ")) + "\n\n")
	elapsed := time.Since(m.scan.started).Round(time.Second)
	switch {
	case m.done == nil:
		b.WriteString(m.spinner.View() + " scanning… " + styleDim.Render(elapsed.String()+" · ctrl+c to stop") + "\n\n")
	case m.done.err != nil:
		b.WriteString(styleError.Render(fmt.Sprintf("scan failed: %v", m.done.err)) + "\n\n")
	default:
		b.WriteString(styleOK.Render("scan finished") + " " + styleDim.Render(elapsed.String()) + "\n\n")
	}
	width := max(m.width-6, 20)
	for _, line := range m.scan.lines {
		b.WriteString(styleDim.Render(truncate(line, width)) + "\n")
	}
	if m.done != nil {
		help := "n new scan · e edit · q quit"
		if m.results != nil {
			help = "r results · " + help
		}
		b.WriteString("\n" + styleDim.Render(help))
	}
	return b.String()
}

// redact shortens the temporary paths the launcher adds; the inventory file
// holds credentials.
func redact(argv []string) []string {
	out := append([]string{}, argv...)
	for i := range out {
		switch {
		case i > 0 && out[i-1] == "--inventory-file":
			out[i] = "<inventory>"
		case strings.HasPrefix(out[i], "json-full,file="):
			out[i] = "json-full"
		}
	}
	return out
}
