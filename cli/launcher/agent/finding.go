// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"fmt"
	"strings"
	"unicode"
)

// Finding is one check result as the results show it.
type Finding struct {
	Title    string
	MRN      string
	Outcome  string // e.g. FAIL
	Severity string // e.g. high; empty unless the check failed
	Impact   int32
	Asset    string
	Platform string
	Policies []string
	// Result says which resources failed and why.
	Result      string
	Error       string
	Description string
	Audit       string
	Remediation string
	MQL         string
}

// DefaultQuestion is what is asked about a finding when the user typed
// nothing.
const DefaultQuestion = "Explain this finding: what it means on this machine, why it matters, and how to fix it safely."

// FindingPrompt is the message that asks about a finding: its details,
// then the user's question. Empty parts are left out.
func FindingPrompt(f Finding, question string) string {
	var b strings.Builder
	b.WriteString("The user is looking at this finding in cnspec's results and asks about it. ")
	b.WriteString("You cannot run commands: give any fix as commands or code blocks for the user to review and run. ")
	b.WriteString("findings and query_details read other checks and assets of the same report, and show puts one in the chat as a finding, with your reason.\n\n")
	b.WriteString(f.Details())
	if q := Clean(question); q != "" {
		question = q
	} else {
		question = DefaultQuestion
	}
	b.WriteString("\nThe user's question:\n" + question)
	return b.String()
}

// Details are the finding's facts: its result, asset, failing resources,
// description, remediation and MQL. Empty parts are left out. What comes from
// the asset stays apart from the rest: its name and platform on one line, its
// error and failing resources in a code block.
func (f Finding) Details() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Check: %s\n", f.Title)
	if f.MRN != "" {
		fmt.Fprintf(&b, "MRN: %s\n", f.MRN)
	}
	result := f.Outcome
	switch {
	case f.Severity != "" && f.Impact > 0:
		result += fmt.Sprintf(" (severity %s, impact %d)", f.Severity, f.Impact)
	case f.Severity != "":
		result += fmt.Sprintf(" (severity %s)", f.Severity)
	case f.Impact > 0:
		result += fmt.Sprintf(" (impact %d)", f.Impact)
	}
	fmt.Fprintf(&b, "Result: %s\n", result)
	if f.Asset != "" {
		asset := oneLine(f.Asset)
		if f.Platform != "" {
			asset += " (" + oneLine(f.Platform) + ")"
		}
		fmt.Fprintf(&b, "Asset: %s\n", asset)
	}
	if len(f.Policies) > 0 {
		fmt.Fprintf(&b, "Policies: %s\n", strings.Join(f.Policies, "; "))
	}
	block := func(title, text, lang string) {
		if text = strings.TrimSpace(text); text == "" {
			return
		}
		if lang != "" || title == "Failing resources" || title == "Error" {
			text = fenced(lang, text)
		}
		fmt.Fprintf(&b, "\n%s:\n%s\n", title, text)
	}
	block("Error", f.Error, "")
	block("Failing resources", f.Result, "")
	block("Description", f.Description, "")
	block("Audit", f.Audit, "")
	block("Remediation", f.Remediation, "")
	block("MQL query", f.MQL, "mql")
	return b.String()
}

// fenced is text in a Markdown code block, whose fence is longer than any run
// of backticks in text.
func fenced(lang, text string) string {
	fence := "```"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	return fence + lang + "\n" + text + "\n" + fence
}

// oneLine is s without line breaks and other control characters.
func oneLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	}), " ")
}
