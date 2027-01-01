// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package requirements

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"go.mondoo.com/cnspec/internal/bundle"
)

// The coverage file says for each requirement which checks cover it, or why none
// does. It is a CSV file for Excel, for the people who wrote the requirements.

// mark tells Excel that a CSV file is UTF-8.
const mark = "\xef\xbb\xbf"

var header = []string{"Requirement ID", "Requirement", "Status", "Shipped checks", "Checks in the saved policy", "Reason", "Source", "Source row"}

// Coverage is the list as CSV.
func (l *List) Coverage() ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(mark)
	w := csv.NewWriter(&b)
	_ = w.Write(header) // the errors are in w.Error
	for _, it := range l.Items("", "") {
		saved := names(it.Saved)
		for _, t := range it.Drafts {
			saved = append(saved, "not saved: "+t)
		}
		reason := it.Reason
		if n := l.unseenOf(it); len(n) > 0 {
			reason = strings.TrimSpace(reason + "\nUntested, no target gave it a result: " + strings.Join(n, ", "))
		}
		row := []string{it.ID, it.Text, string(it.Status), strings.Join(names(it.Shipped), "\n"), strings.Join(saved, "\n"), reason, it.Source, strconv.Itoa(it.Row)}
		for i := range row {
			row[i] = plain(row[i])
		}
		_ = w.Write(row)
	}
	w.Flush()
	return b.Bytes(), w.Error()
}

// unseenOf are the uids of the saved checks for it that nobody saw pass or fail.
func (l *List) unseenOf(it Item) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, c := range it.Saved {
		if l.unseen[c] {
			out = append(out, c.UID)
		}
	}
	return out
}

func names(checks []Check) []string {
	var out []string
	for _, c := range checks {
		out = append(out, c.UID+" ("+c.Policy+")")
	}
	return out
}

// plain keeps Excel from running a cell as a formula: the text comes from a
// file, or from a model that read one.
func plain(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// CanWrite tells whether the coverage may be written to file: it replaces only
// a coverage file, never the user's own table.
func CanWrite(file string) error {
	info, err := os.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("it is not a regular file")
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	want := mark + strings.Join(header, ",") + "\n"
	got := make([]byte, len(want))
	if _, err := io.ReadFull(f, got); err != nil || string(got) != want {
		return errors.New("it exists and is not a coverage file: pick another name")
	}
	return nil
}

// Write writes the coverage to file.
func (l *List) Write(file string) error {
	if err := CanWrite(file); err != nil {
		return err
	}
	data, err := l.Coverage()
	if err != nil {
		return err
	}
	return bundle.WriteFileAtomic(file, data)
}
