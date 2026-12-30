// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"bytes"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// A comment in a bundle can drop the findings of one lint rule:
//
//	# lint:ignore <rule-id> <reason>
//
// The comment is a head comment or a line comment of a YAML node. It drops
// the findings of that rule whose line is in the node: from the line of the
// node to the line before the next node at the same level. A comment at the
// top of the file applies to the whole file, and only such a comment drops a
// finding for the whole file (line 1).
//
// The reason is required. An ignore without a reason, or with a rule that
// does not exist, drops nothing and is a finding of its own. An ignore that
// drops nothing is a finding too, so that an ignore does not stay after the
// cause is fixed.

const (
	// LintIgnoreInvalidRuleID is for a lint:ignore comment without a reason
	// or with an unknown rule.
	LintIgnoreInvalidRuleID = "lint-ignore-invalid"
	// LintIgnoreUnusedRuleID is for a lint:ignore comment that drops no
	// finding.
	LintIgnoreUnusedRuleID = "lint-ignore-unused"
)

// lintIgnorePrefix starts an ignore line of a comment, after the `#`.
const lintIgnorePrefix = "lint:ignore"

var lintIgnoreRules = []Rule{
	{
		ID:          LintIgnoreInvalidRuleID,
		Name:        "Invalid lint:ignore comment",
		Description: "A lint:ignore comment has no reason or names a rule that does not exist. It drops no finding",
	},
	{
		ID:          LintIgnoreUnusedRuleID,
		Name:        "Unused lint:ignore comment",
		Description: "A lint:ignore comment drops no finding. Remove it",
	},
}

// lintIgnore is one lint:ignore line of a comment, and the lines it covers.
type lintIgnore struct {
	ruleID string
	reason string
	// line is the line of the node that has the comment.
	line int
	// from and to are the first and the last line of the node.
	from int
	to   int
	// wholeFile is true for an ignore at the top of the file.
	wholeFile bool
	used      bool
}

// covers reports if the ignore drops the finding.
func (i *lintIgnore) covers(e *Entry, filename string) bool {
	if e.RuleID != i.ruleID || len(e.Location) == 0 || e.Location[0].File != filename {
		return false
	}
	line := e.Location[0].Line
	if line <= 1 {
		return i.wholeFile
	}
	return line >= i.from && line <= i.to
}

// applyLintIgnores drops the findings that a lint:ignore comment of the file
// covers. It adds a finding for each invalid ignore and for each ignore that
// drops nothing.
func applyLintIgnores(filename string, data []byte, entries []*Entry) []*Entry {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		// The parse error is a finding of its own (bundle-invalid).
		return entries
	}

	collector := ignoreCollector{lastLine: bytes.Count(data, []byte("\n")) + 1, known: knownLintRuleIDs()}
	collector.ofDocument(&doc)

	var res []*Entry
	for _, e := range entries {
		if !collector.drops(e, filename) {
			res = append(res, e)
		}
	}
	res = append(res, collector.invalid(filename)...)
	return append(res, collector.unused(filename)...)
}

// knownLintRuleIDs returns the IDs of all lint rules.
func knownLintRuleIDs() map[string]struct{} {
	res := map[string]struct{}{}
	for _, rule := range sarifLinterRules() {
		res[rule.ID] = struct{}{}
	}
	return res
}

// ignoreCollector collects the lint:ignore comments of one file.
type ignoreCollector struct {
	lastLine int
	known    map[string]struct{}
	ignores  []*lintIgnore
	// invalidAt has the invalid ignore lines with the line of their node.
	invalidAt []invalidIgnore
}

// invalidIgnore is a lint:ignore line that drops nothing because it is not
// complete.
type invalidIgnore struct {
	line    int
	comment string
	problem string
}

// ofDocument collects the ignores of the YAML document. The head comment of
// the document, of its root node and of the first key of the root are at the
// top of the file.
func (c *ignoreCollector) ofDocument(doc *yaml.Node) {
	c.add(doc.HeadComment, 1, 1, c.lastLine, true)
	for _, root := range doc.Content {
		c.add(root.HeadComment, 1, 1, c.lastLine, true)
		c.add(root.LineComment, 1, 1, c.lastLine, true)
		if root.Kind == yaml.MappingNode {
			c.ofMapping(root, c.lastLine, true)
			continue
		}
		c.ofChildren(root, 1, c.lastLine)
	}
}

// ofNode collects the ignores of a node that covers the lines from and to,
// and of the nodes inside it.
func (c *ignoreCollector) ofNode(node *yaml.Node, from int, to int) {
	c.add(node.HeadComment, node.Line, from, to, false)
	c.add(node.LineComment, node.Line, from, to, false)
	c.ofChildren(node, from, to)
}

// ofChildren collects the ignores inside a mapping or a sequence.
func (c *ignoreCollector) ofChildren(node *yaml.Node, from int, to int) {
	switch node.Kind {
	case yaml.MappingNode:
		c.ofMapping(node, to, false)
	case yaml.SequenceNode:
		c.ofSequence(node, to)
	}
}

// ofMapping collects the ignores of each key and its value. A key and its
// value cover the lines up to the next key. The head comment of the first key
// of the root is at the top of the file: it applies to the whole file.
func (c *ignoreCollector) ofMapping(node *yaml.Node, to int, isRoot bool) {
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		end := to
		if i+2 < len(node.Content) {
			end = node.Content[i+2].Line - 1
		}
		if isRoot && i == 0 {
			c.add(key.HeadComment, 1, 1, c.lastLine, true)
		} else {
			c.add(key.HeadComment, key.Line, key.Line, end, false)
		}
		c.add(key.LineComment, key.Line, key.Line, end, false)
		c.ofNode(value, key.Line, end)
	}
}

// ofSequence collects the ignores of each item. An item covers the lines up
// to the next item.
func (c *ignoreCollector) ofSequence(node *yaml.Node, to int) {
	for i, item := range node.Content {
		end := to
		if i+1 < len(node.Content) {
			end = node.Content[i+1].Line - 1
		}
		c.ofNode(item, item.Line, end)
	}
}

// add collects the ignore lines of a comment.
func (c *ignoreCollector) add(comment string, line int, from int, to int, wholeFile bool) {
	for _, text := range strings.Split(comment, "\n") {
		rest, ok := ignoreLine(text)
		if !ok {
			continue
		}
		ruleID, reason, _ := strings.Cut(strings.TrimSpace(rest), " ")
		reason = strings.TrimSpace(reason)
		if problem := c.problemOf(ruleID, reason); problem != "" {
			c.invalidAt = append(c.invalidAt, invalidIgnore{line: line, comment: strings.TrimSpace(text), problem: problem})
			continue
		}
		c.ignores = append(c.ignores, &lintIgnore{ruleID: ruleID, reason: reason, line: line, from: from, to: to, wholeFile: wholeFile})
	}
}

// ignoreLine returns the text after `lint:ignore` when the comment line is
// an ignore line.
func ignoreLine(text string) (string, bool) {
	text = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(text), "#"))
	rest, ok := strings.CutPrefix(text, lintIgnorePrefix)
	if !ok || (rest != "" && rest[0] != ' ') {
		return "", false
	}
	return rest, true
}

// problemOf returns why an ignore line is not valid, or "".
func (c *ignoreCollector) problemOf(ruleID string, reason string) string {
	if ruleID == "" {
		return "it names no rule"
	}
	if _, ok := c.known[ruleID]; !ok {
		return fmt.Sprintf("the rule %s does not exist", ruleID)
	}
	if reason == "" {
		return "it has no reason"
	}
	return ""
}

// drops reports if an ignore covers the finding, and marks that ignore as
// used.
func (c *ignoreCollector) drops(e *Entry, filename string) bool {
	dropped := false
	for _, ignore := range c.ignores {
		if ignore.covers(e, filename) {
			ignore.used = true
			dropped = true
		}
	}
	return dropped
}

// invalid returns a finding for each invalid ignore line.
func (c *ignoreCollector) invalid(filename string) []*Entry {
	var res []*Entry
	for _, i := range c.invalidAt {
		res = append(res, &Entry{
			RuleID:   LintIgnoreInvalidRuleID,
			Level:    LevelWarning,
			Message:  fmt.Sprintf("'%s' drops no finding: %s. Use '# lint:ignore <rule-id> <reason>'", i.comment, i.problem),
			Location: []Location{{File: filename, Line: i.line, Column: 1}},
		})
	}
	return res
}

// unused returns a finding for each ignore that dropped nothing.
func (c *ignoreCollector) unused(filename string) []*Entry {
	var res []*Entry
	for _, i := range c.ignores {
		if i.used {
			continue
		}
		res = append(res, &Entry{
			RuleID:   LintIgnoreUnusedRuleID,
			Level:    LevelWarning,
			Message:  fmt.Sprintf("'lint:ignore %s' drops no finding. Remove it", i.ruleID),
			Location: []Location{{File: filename, Line: i.line, Column: 1}},
		})
	}
	return res
}
