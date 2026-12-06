// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"strings"
	"sync"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// Catalog cards show a small pixel icon: a 6×6 bitmap drawn with half
// blocks, so it is 6 cells wide and 3 lines tall, as tall as the card's
// text. Each category has a pictogram in its color; well-known connectors
// get their own pictogram or their product color. The icons are generic
// pictograms, not logos.

const iconSize = 6

// bitmap rows use '.' for an empty pixel and a–d for the palette slots.
type bitmap [iconSize]string

// palette colors the slots a–d of a bitmap.
type palette map[byte]lipgloss.TerminalColor

var (
	bmServer = bitmap{
		"aaaaaa",
		"abaaaa",
		"......",
		"aaaaaa",
		"abaaaa",
		"......",
	}
	bmLaptop = bitmap{
		".aaaa.",
		".abba.",
		".abba.",
		".aaaa.",
		"aaaaaa",
		"......",
	}
	bmTerminal = bitmap{
		"aaaaaa",
		"a....a",
		"ab...a",
		"a.b..a",
		"ab.bba",
		"aaaaaa",
	}
	bmCube = bitmap{
		"..aa..",
		".aaaa.",
		"baaaac",
		"bbaacc",
		"bbbccc",
		".bbcc.",
	}
	bmWhale = bitmap{
		"...b..",
		".bbb..",
		"aaaaaa",
		"aaaaaa",
		".aaaa.",
		"......",
	}
	bmWheel = bitmap{
		".aaaa.",
		"abaaba",
		"aabbaa",
		"aabbaa",
		"abaaba",
		".aaaa.",
	}
	bmCloud = bitmap{
		"......",
		"..aa..",
		".abaa.",
		"aaaaaa",
		"aaaaaa",
		"......",
	}
	bmCloud4 = bitmap{
		"......",
		"..bb..",
		".cbba.",
		"ccddaa",
		"cdddda",
		"......",
	}
	bmCode = bitmap{
		"....b.",
		".a.ba.",
		"a.b..a",
		".a..a.",
		"......",
		"......",
	}
	bmBlocks = bitmap{
		".a.a..",
		".a.a.a",
		"...a.a",
		"...a..",
		"......",
		"......",
	}
	bmKey = bitmap{
		"......",
		"aaa...",
		"a.aaaa",
		"aaa..a",
		"......",
		"......",
	}
	bmWindow = bitmap{
		"aaaaaa",
		"aaaaaa",
		"a....a",
		"a.bbba",
		"a.bb.a",
		"aaaaaa",
	}
	bmShield = bitmap{
		"aaabbb",
		"aaabbb",
		"aaabbb",
		".aabb.",
		"..ab..",
		"......",
	}
	bmDatabase = bitmap{
		".bbbb.",
		"aaaaaa",
		".bbbb.",
		"aaaaaa",
		".aaaa.",
		"......",
	}
	bmSparkle = bitmap{
		"..a..b",
		".aaa..",
		"aaaaa.",
		".aaa..",
		"..a...",
		"......",
	}
	bmBranch = bitmap{
		"b...b.",
		"a...a.",
		"a...a.",
		"a..a..",
		"aaa...",
		"b.....",
	}
	bmGrid = bitmap{
		"aa.bb.",
		"aa.bb.",
		"......",
		"cc.dd.",
		"cc.dd.",
		"......",
	}
)

// categoryIcons are the pictograms of the categories.
var categoryIcons = map[string]bitmap{
	"Hosts & Devices":            bmServer,
	"Containers & Kubernetes":    bmCube,
	"Cloud & Virtualization":     bmCloud,
	"Infrastructure as Code":     bmCode,
	"Identity & Access":          bmKey,
	"SaaS":                       bmWindow,
	"Network & Security Devices": bmShield,
	"Databases":                  bmDatabase,
	"AI & LLM":                   bmSparkle,
	"Developer & Supply Chain":   bmBranch,
}

// connectorIcon overrides a connector's pictogram, its color, or both.
type connectorIcon struct {
	shape *bitmap
	color string   // the base color; the category's when empty
	pal   []string // explicit colors for a, b, c, d
}

func hex(c string) lipgloss.TerminalColor { return lipgloss.Color(c) }

var (
	white = lipgloss.AdaptiveColor{Light: "#FFFFFF", Dark: "#FFFFFF"}

	connectorIcons = map[string]connectorIcon{
		"local":        {shape: &bmLaptop},
		"ssh":          {shape: &bmTerminal},
		"winrm":        {shape: &bmGrid, pal: []string{"#00A4EF", "#00A4EF", "#00A4EF", "#00A4EF"}},
		"docker":       {shape: &bmWhale, color: "#2496ED"},
		"k8s":          {shape: &bmWheel, color: "#326CE5"},
		"aws":          {color: "#FF9900"},
		"azure":        {color: "#0078D4"},
		"gcp":          {shape: &bmCloud4, pal: []string{"#4285F4", "#EA4335", "#FBBC05", "#34A853"}},
		"oci":          {color: "#C74634"},
		"alicloud":     {color: "#FF6A00"},
		"digitalocean": {color: "#0080FF"},
		"terraform":    {shape: &bmBlocks, color: "#7B42BC"},
		"opentofu":     {shape: &bmBlocks, color: "#FFDA18"},
		"github":       {shape: &bmBranch},
		"gitlab":       {shape: &bmBranch, color: "#FC6D26"},
		"ms365":        {shape: &bmGrid, pal: []string{"#F25022", "#7FBA00", "#00A4EF", "#FFB900"}},
	}
)

// iconPalette is a connector's palette: its explicit colors, or a = the
// base color, b lighter, c darker, d the same as a.
func iconPalette(name, category string) palette {
	ov := connectorIcons[name]
	if len(ov.pal) == 4 {
		return palette{'a': hex(ov.pal[0]), 'b': hex(ov.pal[1]), 'c': hex(ov.pal[2]), 'd': hex(ov.pal[3])}
	}
	base, ok := categoryColors[category]
	if !ok {
		base = colorDim
	}
	switch {
	case ov.color != "":
		base = lipgloss.AdaptiveColor{Light: ov.color, Dark: ov.color}
	case name == "github":
		base = colorText
	}
	p := palette{
		'a': base,
		'b': lipgloss.AdaptiveColor{Light: mix(base.Light, "#FFFFFF", 0.45), Dark: mix(base.Dark, "#FFFFFF", 0.45)},
		'c': lipgloss.AdaptiveColor{Light: mix(base.Light, "#000000", 0.35), Dark: mix(base.Dark, "#000000", 0.35)},
		'd': base,
	}
	if name == "k8s" {
		p['b'] = white
	}
	return p
}

func iconShape(name, category string) bitmap {
	if ov, ok := connectorIcons[name]; ok && ov.shape != nil {
		return *ov.shape
	}
	if b, ok := categoryIcons[category]; ok {
		return b
	}
	return bmGrid
}

// mix blends two #RRGGBB colors: t = 0 is a, t = 1 is b.
func mix(a, b string, t float64) string {
	var ar, ag, ab, br, bg, bb int
	if _, err := fmt.Sscanf(a, "#%02x%02x%02x", &ar, &ag, &ab); err != nil {
		return a
	}
	if _, err := fmt.Sscanf(b, "#%02x%02x%02x", &br, &bg, &bb); err != nil {
		return a
	}
	f := func(x, y int) int { return int(float64(x)*(1-t) + float64(y)*t + 0.5) }
	return fmt.Sprintf("#%02X%02X%02X", f(ar, br), f(ag, bg), f(ab, bb))
}

// renderBitmap draws a bitmap as 3 lines of half blocks: the upper pixel
// is the foreground of ▀, the lower one its background.
func renderBitmap(bm bitmap, p palette) string {
	lines := make([]string, 0, iconSize/2)
	for y := 0; y < iconSize; y += 2 {
		var b strings.Builder
		// cells of the same colors are one run: one escape sequence each
		for x := 0; x < iconSize; {
			top, bot := bm[y][x], bm[y+1][x]
			n := 1
			for x+n < iconSize && bm[y][x+n] == top && bm[y+1][x+n] == bot {
				n++
			}
			b.WriteString(cells(p[top], p[bot], n))
			x += n
		}
		lines = append(lines, b.String())
	}
	return strings.Join(lines, "\n")
}

// cells are n cells of half blocks: top over bot, either one empty (nil).
func cells(top, bot lipgloss.TerminalColor, n int) string {
	switch {
	case top == nil && bot == nil:
		return strings.Repeat(" ", n)
	case bot == nil:
		return lipgloss.NewStyle().Foreground(top).Render(strings.Repeat("▀", n))
	case top == nil:
		return lipgloss.NewStyle().Foreground(bot).Render(strings.Repeat("▄", n))
	}
	return lipgloss.NewStyle().Foreground(top).Background(bot).Render(strings.Repeat("▀", n))
}

var iconCache = struct {
	sync.Mutex
	m map[string]string
}{m: map[string]string{}}

// cardIcon is the icon of a card, as lines: the pixel icon, or the letter
// badge on a terminal without colors, where half blocks would be blots.
func cardIcon(e entry) []string {
	profile := lipgloss.ColorProfile()
	if profile == termenv.Ascii {
		return []string{badge(e), "    ", "    "}
	}
	key := fmt.Sprintf("%s|%s|%d|%t", e.Name, e.Category, profile, lipgloss.HasDarkBackground())
	iconCache.Lock()
	defer iconCache.Unlock()
	s, ok := iconCache.m[key]
	if !ok {
		s = renderBitmap(iconShape(e.Name, e.Category), iconPalette(e.Name, e.Category))
		iconCache.m[key] = s
	}
	return strings.Split(s, "\n")
}
