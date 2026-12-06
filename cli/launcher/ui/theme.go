// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Styles of the catalog and the form, on top of the shared ones in
// ui.go.
var (
	colorText  = lipgloss.AdaptiveColor{Light: "#1A1A1A", Dark: "#F0F0F0"}
	colorFaint = lipgloss.AdaptiveColor{Light: "#A0A0A8", Dark: "#5E5E6A"}

	styleStrong = lipgloss.NewStyle().Bold(true).Foreground(colorText)
	styleFaint  = lipgloss.NewStyle().Foreground(colorFaint)
)

// categoryColors tint a connector's badge by its category.
var categoryColors = map[string]lipgloss.AdaptiveColor{
	"Hosts & Devices":            {Light: "#2E7D32", Dark: "#5CC46A"},
	"Containers & Kubernetes":    {Light: "#1565C0", Dark: "#5AA9F5"},
	"Cloud & Virtualization":     {Light: "#B25E00", Dark: "#F5A04A"},
	"Infrastructure as Code":     {Light: "#6A1B9A", Dark: "#C07BE8"},
	"Identity & Access":          {Light: "#AD1457", Dark: "#F26FA5"},
	"SaaS":                       {Light: "#00796B", Dark: "#4FD1BD"},
	"Network & Security Devices": {Light: "#C62828", Dark: "#F27171"},
	"Databases":                  {Light: "#4E5BA6", Dark: "#93A0F0"},
	"AI & LLM":                   {Light: "#8D6E00", Dark: "#E8C84A"},
	"Developer & Supply Chain":   {Light: "#455A64", Dark: "#A3B6C0"},
}

func categoryColor(cat string) lipgloss.TerminalColor {
	if c, ok := categoryColors[cat]; ok {
		return c
	}
	return colorDim
}

// badge is a connector's glyph on its category color.
func badge(e entry) string {
	return lipgloss.NewStyle().Bold(true).
		Foreground(lipgloss.AdaptiveColor{Light: "#FFFFFF", Dark: "#14141C"}).
		Background(categoryColor(e.Category)).
		Render(" " + glyph(e.title) + " ")
}

// screenHeader is the first two lines of a screen, as on the results
// screen: the cnspec badge with a breadcrumb, then a summary.
func screenHeader(width int, crumbs []string, summary string) string {
	crumbs = slices.Clone(crumbs)
	for i := range crumbs[:len(crumbs)-1] {
		crumbs[i] = styleDim.Render(crumbs[i])
	}
	crumbs[len(crumbs)-1] = styleTitle.Render(crumbs[len(crumbs)-1])
	line1 := styleBadge.Render("cnspec") + "  " + strings.Join(crumbs, styleDim.Render(" › "))
	return ansi.Truncate(line1, width, "…") + "\n" + ansi.Truncate(summary, width, "…")
}
