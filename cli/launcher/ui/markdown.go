// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// renderMarkdown renders the Markdown that check documentation is written in
// as styled terminal text, wrapped to width: headings, paragraphs, bold and
// italic text, inline code, links, lists, block quotes and fenced code.
// Anything else is kept as text. Check docs use a small subset of Markdown,
// so a small renderer is enough and keeps a full Markdown stack out of the
// binary.
func renderMarkdown(src string, width int) string {
	width = max(width, 12)
	blocks := parseMarkdown(src)
	var out []string
	for i, b := range blocks {
		if i > 0 && (b.gap || b.kind != mdItem || blocks[i-1].kind != mdItem) {
			out = append(out, "")
		}
		out = append(out, b.render(width)...)
	}
	return strings.Join(out, "\n")
}

type mdKind int

const (
	mdPara mdKind = iota
	mdHeading
	mdItem
	mdCode
	mdQuote
	mdTable
)

type mdBlock struct {
	kind   mdKind
	indent int    // columns the block is indented by in the source
	marker string // list marker: "•" or "1."
	text   string // paragraphs, headings, items and quotes
	lines  []string
	gap    bool // a blank line preceded the block
}

var (
	mdItemRe     = regexp.MustCompile(`^([-*+]|\d{1,3}[.)])\s+(.*)$`)
	mdHeadingRe  = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*$`)
	mdBoldOnlyRe = regexp.MustCompile(`^(\*\*|__)([^*_]+)(\*\*|__):?$`)
)

func parseMarkdown(src string) []mdBlock {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var blocks []mdBlock
	var cur *mdBlock
	gap := false
	flush := func() {
		if cur != nil {
			blocks = append(blocks, *cur)
			cur = nil
		}
	}
	start := func(b mdBlock) {
		flush()
		b.gap = gap
		gap = false
		cur = &b
	}

	for i := 0; i < len(lines); i++ {
		line := strings.ReplaceAll(lines[i], "\t", "    ")
		trimmed := strings.TrimLeft(line, " ")
		indent := len(line) - len(trimmed)
		trimmed = strings.TrimRight(trimmed, " ")

		switch {
		case trimmed == "":
			flush()
			gap = len(blocks) > 0
		case strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~"):
			fence := trimmed[:3]
			start(mdBlock{kind: mdCode, indent: indent})
			for i++; i < len(lines); i++ {
				l := strings.ReplaceAll(lines[i], "\t", "    ")
				if strings.HasPrefix(strings.TrimSpace(l), fence) {
					break
				}
				cur.lines = append(cur.lines, strings.TrimRight(trimIndent(l, indent), " "))
			}
			flush()
		case mdHeadingRe.MatchString(trimmed):
			m := mdHeadingRe.FindStringSubmatch(trimmed)
			start(mdBlock{kind: mdHeading, indent: indent, text: m[2]})
			flush()
		case mdItemRe.MatchString(trimmed):
			m := mdItemRe.FindStringSubmatch(trimmed)
			marker := m[1]
			if len(marker) == 1 && strings.ContainsAny(marker, "-*+") {
				marker = "•"
			}
			start(mdBlock{kind: mdItem, indent: indent, marker: marker, text: m[2]})
		case strings.HasPrefix(trimmed, ">"):
			text := strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
			if cur != nil && cur.kind == mdQuote {
				cur.text += " " + text
			} else {
				start(mdBlock{kind: mdQuote, indent: indent, text: text})
			}
		case strings.HasPrefix(trimmed, "|"):
			if cur == nil || cur.kind != mdTable {
				start(mdBlock{kind: mdTable, indent: indent})
			}
			cur.lines = append(cur.lines, trimmed)
		case cur != nil && (cur.kind == mdPara || cur.kind == mdItem || cur.kind == mdQuote):
			cur.text += " " + trimmed
		default:
			start(mdBlock{kind: mdPara, indent: indent, text: trimmed})
		}
	}
	flush()
	return blocks
}

func trimIndent(s string, n int) string {
	for i := 0; i < n && strings.HasPrefix(s, " "); i++ {
		s = s[1:]
	}
	return s
}

func (b mdBlock) render(width int) []string {
	pad := strings.Repeat(" ", min(b.indent, width/3))
	avail := width - len(pad)
	switch b.kind {
	case mdHeading:
		return wrapWords(inlineTokens(b.text, mdBold|mdHead), avail, pad, pad)
	case mdItem:
		hang := pad + strings.Repeat(" ", lipgloss.Width(b.marker)+1)
		return wrapWords(inlineTokens(b.text, 0), avail-lipgloss.Width(b.marker)-1,
			pad+styleMdMarker.Render(b.marker)+" ", hang)
	case mdCode:
		return codeBlock(b.lines, avail, pad)
	case mdQuote:
		bar := styleMdQuote.Render("│") + " "
		return wrapWords(inlineTokens(b.text, mdItalic), avail-2, pad+bar, pad+bar)
	case mdTable:
		return table(b.lines, avail, pad)
	}
	if m := mdBoldOnlyRe.FindStringSubmatch(b.text); m != nil {
		return wrapWords(inlineTokens(m[2], mdBold|mdHead), avail, pad, pad)
	}
	return wrapWords(inlineTokens(b.text, 0), avail, pad, pad)
}

// codeBlock renders preformatted lines as an indented block on a shaded
// background, wrapping lines that do not fit instead of cutting them.
func codeBlock(lines []string, width int, pad string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	inner := max(width-2, 4)
	var out []string
	for _, l := range lines {
		for _, w := range strings.Split(ansi.Hardwrap(strings.ReplaceAll(l, "\t", "    "), inner, true), "\n") {
			out = append(out, pad+styleCodeBlock.Width(width).Render(w))
		}
	}
	return out
}

type mdStyle int

const (
	mdBold mdStyle = 1 << iota
	mdItalic
	mdCodeSpan
	mdLink
	mdURL
	mdHead
)

type mdToken struct {
	text  string
	style mdStyle
	space bool // whitespace precedes the token
}

// inlineTokens splits text into words, each carrying the inline style it is
// in. Code spans keep their spaces as separate words of code.
func inlineTokens(text string, base mdStyle) []mdToken {
	var toks []mdToken
	space := false
	emit := func(s string, st mdStyle) {
		for i, w := range strings.Split(s, " ") {
			if i > 0 {
				space = true
			}
			if w == "" {
				continue
			}
			if len(toks) > 0 && !space {
				last := &toks[len(toks)-1]
				if last.style == st {
					last.text += w
					continue
				}
			}
			toks = append(toks, mdToken{text: w, style: st, space: space})
			space = false
		}
	}
	var parse func(s string, st mdStyle)
	parse = func(s string, st mdStyle) {
		var plain strings.Builder
		out := func() {
			if plain.Len() > 0 {
				emit(plain.String(), st)
				plain.Reset()
			}
		}
		for i := 0; i < len(s); i++ {
			c := s[i]
			switch {
			case c == '\\' && i+1 < len(s) && strings.IndexByte("\\`*_{}[]()#+-.!<>|~", s[i+1]) >= 0:
				plain.WriteByte(s[i+1])
				i++
				continue
			case c == '`':
				if j := strings.IndexByte(s[i+1:], '`'); j >= 0 {
					out()
					emit(s[i+1:i+1+j], st|mdCodeSpan)
					i += j + 1
					continue
				}
			case (c == '*' || c == '_') && i+1 < len(s) && s[i+1] == c:
				if j := strings.Index(s[i+2:], s[i:i+2]); j > 0 {
					out()
					parse(s[i+2:i+2+j], st|mdBold)
					i += j + 3
					continue
				}
			case c == '*' && i+1 < len(s) && s[i+1] != ' ':
				if j := strings.IndexByte(s[i+1:], '*'); j > 0 && s[i+j] != ' ' {
					out()
					parse(s[i+1:i+1+j], st|mdItalic)
					i += j + 1
					continue
				}
			case c == '[':
				if m := mdLinkRe.FindStringSubmatch(s[i:]); m != nil {
					out()
					parse(m[1], st|mdLink)
					if m[2] != "" && m[2] != m[1] {
						emit(" ("+m[2]+")", st|mdURL)
					}
					i += len(m[0]) - 1
					continue
				}
			}
			plain.WriteByte(c)
		}
		out()
	}
	parse(text, base)
	return toks
}

var mdLinkRe = regexp.MustCompile(`^\[([^\]]+)\]\(([^)\s]*)\)`)

// wrapWords lays tokens out greedily in lines of at most width cells, the
// first line starting with first and the rest with hang. Tokens with no
// space between them stay on one line; a word wider than a line is split,
// at a boundary in it when there is one (softCut).
func wrapWords(toks []mdToken, width int, first, hang string) []string {
	width = max(width, 4)
	var lines []string
	var line strings.Builder
	used := 0
	prefix := first
	newline := func() {
		lines = append(lines, prefix+line.String())
		line.Reset()
		used = 0
		prefix = hang
	}
	for i := 0; i < len(toks); {
		j := i + 1
		w := lipgloss.Width(toks[i].text)
		for j < len(toks) && !toks[j].space {
			w += lipgloss.Width(toks[j].text)
			j++
		}
		sep := 0
		if used > 0 {
			sep = 1
		}
		if used > 0 && used+sep+w > width {
			newline()
			sep = 0
		}
		if sep > 0 {
			line.WriteString(" ")
			used++
		}
		for _, t := range toks[i:j] {
			text := t.text
			for used+lipgloss.Width(text) > width {
				part := softCut(ansi.Truncate(text, width-used, ""))
				if part == "" && used > 0 {
					newline()
					continue
				}
				line.WriteString(mdRender(part, t.style))
				newline()
				text = text[len(part):]
			}
			line.WriteString(mdRender(text, t.style))
			used += lipgloss.Width(text)
		}
		i = j
	}
	if used > 0 || len(lines) == 0 {
		newline()
	}
	return lines
}

// softCut shortens the cut of a word too long for its line so that it ends
// where a reader sees a boundary: after . / _ - : or before a capital that
// follows a lower-case letter. subject.commonName breaks into "subject." and
// "commonName", not "subject.commo" and "nName". Only the second half of the
// cut is searched, so a line is never left mostly empty; without a boundary
// there the cut stays as it is.
func softCut(part string) string {
	r := []rune(part)
	for i := len(r) - 1; i > 0 && i >= (len(r)+1)/2; i-- {
		prev, cur := r[i-1], r[i]
		if strings.ContainsRune("./_-:", prev) || (unicode.IsLower(prev) && unicode.IsUpper(cur)) {
			return string(r[:i])
		}
	}
	return part
}

func mdRender(s string, st mdStyle) string {
	if st == 0 {
		return s
	}
	return mdStyles[st].Render(s)
}

// mdStyles are the styles of every combination of mdStyle flags, built
// once: lipgloss applies the color profile when it renders.
var mdStyles = func() (out [2 * mdHead]lipgloss.Style) {
	for st := range out {
		out[st] = mdStyleOf(mdStyle(st))
	}
	return out
}()

func mdStyleOf(st mdStyle) lipgloss.Style {
	style := lipgloss.NewStyle()
	if st&mdHead != 0 {
		style = style.Inherit(styleMdHeading)
	}
	if st&mdBold != 0 {
		style = style.Bold(true)
	}
	if st&mdItalic != 0 {
		style = style.Italic(true)
	}
	if st&mdLink != 0 {
		style = style.Underline(true)
	}
	if st&mdURL != 0 {
		style = style.Inherit(styleDim)
	}
	if st&mdCodeSpan != 0 {
		style = style.Inherit(styleCode)
	}
	return style
}
