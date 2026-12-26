// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"os"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"go.mondoo.com/cnspec/cli/reporter"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/reports/reportdoc"
	"sigs.k8s.io/yaml"
)

// What the screens share to draw results: outcome and severity styles,
// cells, boxes and key help, and the export of a report.

var outcomeStyle = map[reportdoc.Outcome]lipgloss.Style{
	reportdoc.OutcomeFail:  styleError,
	reportdoc.OutcomeError: styleWarn,
	reportdoc.OutcomePass:  styleOK,
}

func outcomeStyleOf(o reportdoc.Outcome) lipgloss.Style {
	if s, ok := outcomeStyle[o]; ok {
		return s
	}
	return styleDim
}

var severityColor = map[string]lipgloss.AdaptiveColor{
	policy.ScoreRatingTextCritical: {Light: "#B0003A", Dark: "#FF4D79"},
	policy.ScoreRatingTextHigh:     {Light: "#C2410C", Dark: "#FF8A4C"},
	policy.ScoreRatingTextMedium:   {Light: "#8A6100", Dark: "#F2C744"},
	policy.ScoreRatingTextLow:      {Light: "#1D5FC9", Dark: "#6EA8FF"},
}

const severityWidth = len(policy.ScoreRatingTextCritical)

// gradeCell is a score and its letter grade; padded for a list column.
func gradeCell(s *policy.Score, padded bool) cell {
	if s == nil || s.Type != policy.ScoreType_Result {
		return cell{}
	}
	style := styleDim
	if c, ok := severityColor[reportdoc.RiskSeverityLabel(reportdoc.ScoreRisk(s))]; ok {
		style = lipgloss.NewStyle().Bold(true).Foreground(c)
	}
	if padded {
		return cell{fmt.Sprintf("%3d %s", s.Value, s.Rating().Letter()), style}
	}
	return cell{fmt.Sprintf("%d %s", s.Value, s.Rating().Letter()), style}
}

// cell is a piece of a list row with its style.
type cell struct {
	text  string
	style lipgloss.Style
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// box draws lines in a rounded border w cells wide and h lines high, with a
// title and a label on the top edge and a label on the bottom edge. The
// focused box is drawn in the accent colour.
func box(lines []string, w, h int, title, topRight, bottomRight string, focused bool) string {
	border, titleStyle := styleBorder, styleDim.Bold(true)
	if focused {
		border, titleStyle = styleAccent, styleTitle
	}
	edge := func(left, right, label, label2 string) string {
		fill := w - 4
		s := ""
		if label != "" {
			s = " " + label + " "
			fill -= lipgloss.Width(s)
			s = titleStyle.Render(s)
		}
		r := ""
		if label2 != "" {
			r = " " + label2 + " "
			fill -= lipgloss.Width(r)
			r = styleDim.Render(r)
		}
		if fill < 0 {
			return border.Render(left + strings.Repeat("─", w-2) + right)
		}
		return border.Render(left+"─") + s + border.Render(strings.Repeat("─", fill)) + r + border.Render("─"+right)
	}
	out := []string{edge("╭", "╮", title, topRight)}
	inner := w - 4
	side := border.Render("│")
	for i := 0; i < h-2; i++ {
		line := ""
		if i < len(lines) {
			// a line break in it would push the lines under it down
			line = ansi.Truncate(strings.ReplaceAll(lines[i], "\n", " "), inner, "")
		}
		out = append(out, side+" "+line+strings.Repeat(" ", max(inner-lipgloss.Width(line), 0))+" "+side)
	}
	out = append(out, edge("╰", "╯", "", bottomRight))
	return strings.Join(out, "\n")
}

type keyHelp struct {
	key, desc string
	rank      int // keys with a lower rank are dropped first when space is short
}

// fitHelp renders key help on one line, dropping the least important keys
// until it fits in width.
func fitHelp(keys []keyHelp, width int) string {
	sep := styleDim.Render(" · ")
	for {
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = styleKey.Render(k.key) + " " + styleDim.Render(k.desc)
		}
		line := strings.Join(parts, sep)
		if lipgloss.Width(line) <= width || len(keys) <= 1 {
			return ansi.Truncate(line, width, "…")
		}
		drop := 0
		for i, k := range keys {
			if k.rank < keys[drop].rank {
				drop = i
			}
		}
		keys = slices.Delete(slices.Clone(keys), drop, drop+1)
	}
}

// exportMsg asks to write the results to a file, which the user confirms.
type exportMsg struct{ format string }

// export asks before it writes the last results opened to the current
// directory.
func (m *model) export(format string) {
	s := m.scanByID(m.shownScan)
	if s == nil || s.Report == nil {
		m.note("no results to export yet; /scan starts a scan")
		return
	}
	coll := s.Report
	m.confirm("Write these results, findings and all, to a "+strings.ToUpper(format)+" file in the current directory?", "Write",
		func() tea.Msg {
			name, err := exportReport(coll, format)
			return exportDoneMsg{name, err}
		})
}

// exportDoneMsg is a written export.
type exportDoneMsg struct {
	name string
	err  error
}

// exportReport writes the report as json-v2 or yaml-v2 to a new file in the
// current directory, readable only by this user; it never overwrites a
// file or follows a link put in its place.
func exportReport(c *policy.ReportCollection, format string) (string, error) {
	rep, err := reporter.ConvertToProto(c)
	if err != nil {
		return "", err
	}
	data, err := rep.ToJSON()
	if err == nil && format == "yaml" {
		data, err = yaml.JSONToYAML(data)
	}
	if err != nil {
		return "", err
	}
	name := "cnspec-report-" + now().Format("20060102-150405") + "." + format
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return "", err
	}
	return name, f.Close()
}
