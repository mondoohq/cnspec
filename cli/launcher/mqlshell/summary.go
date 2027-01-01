// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package mqlshell

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.mondoo.com/mql/llx"
)

// CompileError is a query that did not compile.
type CompileError struct{ Err error }

func (e *CompileError) Error() string { return e.Err.Error() }
func (e *CompileError) Unwrap() error { return e.Err }

// NotApplicableError is a query for what the target does not have, such as the
// processes of a stored file system. The query itself may be right.
type NotApplicableError struct{ text string }

func (e *NotApplicableError) Error() string { return e.text }

// WithText is err with another text, such as one without secrets. Of its
// kinds it keeps only NotApplicableError: the rest of err may hold the old text.
func WithText(err error, text string) error {
	var lacks *NotApplicableError
	if errors.As(err, &lacks) || llx.KindOf(err) == llx.ErrorKind_ERROR_KIND_NOT_APPLICABLE {
		return &NotApplicableError{text}
	}
	return errors.New(text)
}

// Summarize says in one line what a query returned, the same way for the
// user's queries, the agent's and the results: "1,019 packages · name,
// version", "3 users", "0 matches", "macos", "✓ passed", "✗ failed: …",
// "map · 42 keys", "✗ compile error: …". A run over a second adds its time.
func Summarize(src string, res Result, err error, took time.Duration) string {
	s := summarize(src, res, err)
	if took >= time.Second {
		s += " · " + took.Round(100*time.Millisecond).String()
	}
	return s
}

func summarize(src string, res Result, err error) string {
	if err != nil {
		msg := firstLine(err.Error())
		var ce *CompileError
		if errors.As(err, &ce) {
			return "✗ compile error: " + strings.TrimPrefix(msg, "failed to compile MQL: ")
		}
		return "✗ runtime error: " + msg
	}
	printed := strings.TrimSpace(dropDeprecated(res.Printed))
	switch {
	case strings.HasPrefix(printed, "[ok]"):
		return "✓ passed"
	case strings.HasPrefix(printed, "[failed]"):
		return failed(src, printed)
	}
	var v any
	if json.Unmarshal([]byte(res.JSON), &v) != nil {
		if n, capped := printedItems(printed); n > 0 { // cut short: count what was printed
			at := ""
			if capped || res.Truncated > 0 {
				at = "over "
			}
			return at + count(n) + " " + noun(src, n)
		}
		return "result cut at " + kb(len(res.JSON))
	}
	if l, ok := v.([]any); ok && len(l) == 1 { // a block's result: one object around the list
		if obj, ok := l[0].(map[string]any); ok && len(obj) == 1 {
			for _, inner := range obj {
				if il, ok := inner.([]any); ok {
					v = il
				}
			}
		}
	}
	switch v := v.(type) {
	case []any:
		if len(v) == 0 {
			if strings.Contains(src, ".where(") {
				return "0 matches"
			}
			return "0 " + noun(src, 0)
		}
		s := count(len(v)) + " " + noun(src, len(v))
		if res.Truncated > 0 {
			s = "over " + s
		}
		if obj, ok := v[0].(map[string]any); ok && hasBlock(src) {
			s += " · " + strings.Join(fields(src, obj), ", ")
		}
		return s
	case map[string]any:
		if hasBlock(src) {
			return fmt.Sprintf("%d %s · %s", len(v), plural(len(v), "field", "fields"), strings.Join(fields(src, v), ", "))
		}
		return fmt.Sprintf("map · %s %s", count(len(v)), plural(len(v), "key", "keys"))
	case string:
		if v == "" {
			return `""`
		}
		return clip(firstLine(v), 60)
	case nil:
		return "null"
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}

// failed sums up a failed assertion from the printed result.
func failed(src, printed string) string {
	lines := strings.Split(printed, "\n")
	var expected, actual string
	for _, l := range lines[1:] {
		t := strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(t, "expected:"):
			expected = strings.TrimSpace(strings.TrimPrefix(t, "expected:"))
		case strings.HasPrefix(t, "actual:"):
			actual = strings.TrimSpace(strings.TrimPrefix(t, "actual:"))
		}
	}
	if expected != "" && actual != "" && actual != "[" {
		return clip(fmt.Sprintf("✗ failed: expected %s, got %s", expected, actual), 100)
	}
	// .all() and the like list what failed: "  0: user {" … "name: …"
	n, first := 0, ""
	for _, l := range lines[1:] {
		if itemLine.MatchString(l) {
			n++
		} else if n == 1 && first == "" {
			if t := strings.TrimSpace(l); strings.HasPrefix(t, "name:") {
				first = strings.Trim(strings.TrimSpace(strings.TrimPrefix(t, "name:")), `"`)
			}
		}
	}
	if n == 0 {
		return "✗ failed"
	}
	s := fmt.Sprintf("✗ failed: %s %s", count(n), noun(src, n))
	if first != "" {
		s += " (" + first
		if n > 1 {
			s += ", …"
		}
		s += ")"
	}
	return clip(s, 100)
}

var itemLine = regexp.MustCompile(`^    \d+: `)

// printedItems counts the top-level items of a printed list.
func printedItems(printed string) (n int, capped bool) {
	for _, l := range strings.Split(printed, "\n") {
		if topItem.MatchString(l) {
			n++
		}
		if strings.HasPrefix(l, "… ") {
			capped = true
		}
	}
	return n, capped
}

var topItem = regexp.MustCompile(`^  \d+: `)

// methods are the list functions a noun is not taken from.
var methods = map[string]bool{
	"where": true, "list": true, "all": true, "any": true, "none": true, "one": true, "contains": true,
	"map": true, "sample": true, "first": true, "last": true, "length": true, "where.list": true,
	"duplicates": true, "unique": true, "in": true, "containsOnly": true, "containsNone": true, "containsAll": true,
}

var path = regexp.MustCompile(`^[A-Za-z_][\w]*(\.[A-Za-z_][\w]*)*`)

// noun names the items of a list after the resource asked: "packages",
// "users"; one is "package", "user".
func noun(src string, n int) string {
	segs := strings.Split(path.FindString(strings.TrimSpace(src)), ".")
	var kept []string
	for _, s := range segs {
		if methods[s] {
			break
		}
		kept = append(kept, s)
	}
	word := "items"
	for i := len(kept) - 1; i >= 0; i-- { // "ports.listening" counts ports
		if w := kept[i]; strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
			word = w
			break
		}
	}
	if n == 1 {
		switch {
		case strings.HasSuffix(word, "sses"), strings.HasSuffix(word, "xes"):
			return strings.TrimSuffix(word, "es")
		default:
			return strings.TrimSuffix(word, "s")
		}
	}
	return word
}

// fields lists an object's keys in the order the query's block asks them.
func fields(src string, obj map[string]any) []string {
	block := src
	if i := strings.LastIndex(src, "{"); i >= 0 {
		block = src[i:]
	}
	at := map[string]int{}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		i := strings.Index(block, k)
		if i < 0 {
			i = len(block)
		}
		at[k] = i
		keys = append(keys, k)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		if at[keys[i]] != at[keys[j]] {
			return at[keys[i]] < at[keys[j]]
		}
		return keys[i] < keys[j]
	})
	return keys
}

func hasBlock(src string) bool { return strings.Contains(src, "{") }

func dropDeprecated(s string) string {
	for strings.HasPrefix(s, "deprecated: ") {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			return ""
		}
		s = s[i+1:]
	}
	return s
}

// count writes a number with thousands separators: 1,019.
func count(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func kb(n int) string { return fmt.Sprintf("%d kB", (n+1023)/1024) }

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " …"
	}
	return s
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
