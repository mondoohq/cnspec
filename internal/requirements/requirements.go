// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package requirements keeps a list of requirements from a table and what
// became of each: covered by a check cnspec ships or by a new one, not
// testable, or open. The agent in `cnspec agent` works through the list, and
// cnspec keeps it, so that no row depends on what a model remembers.
package requirements

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"go.mondoo.com/cnspec/internal/document"
)

// Status is what became of a requirement.
type Status string

const (
	Open       Status = "open"
	Shipped    Status = "shipped"    // a check cnspec ships covers it
	Drafted    Status = "drafted"    // a new check for it waits to be saved
	Saved      Status = "saved"      // a check for it is in a policy file
	Untestable Status = "untestable" // cnspec cannot test it
)

// Statuses are all of them.
var Statuses = []string{string(Open), string(Shipped), string(Drafted), string(Saved), string(Untestable)}

const (
	// MaxItems is how many requirements a list holds.
	MaxItems = 5000
	// maxID is the longest ID, in bytes: a longer one is another column's text.
	maxID = 100
	// headerRows is how far down a table its header is looked for.
	headerRows = 50
)

// Check is a check that covers a requirement.
type Check struct {
	UID string `json:"uid"`
	// Policy is the policy's uid, or the file the check was saved to.
	Policy string `json:"policy"`
}

// Item is a requirement.
type Item struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	// More are the values of the other columns asked for.
	More map[string]string `json:"more,omitempty"`
	// Source is the file, with the sheet of a workbook, and Row the row in it.
	Source string `json:"-"`
	Row    int    `json:"-"`

	Status Status `json:"status"`
	// Shipped, Saved and Drafts are the checks for it; drafts have a title only.
	Shipped []Check  `json:"shipped,omitempty"`
	Saved   []Check  `json:"saved,omitempty"`
	Drafts  []string `json:"drafts,omitempty"`
	// Reason says why it is not testable or still open.
	Reason string `json:"reason,omitempty"`

	// impact is its severity, 1 to 100, for the copies of shipped checks; 0
	// when the user's table has none
	impact int

	// copied are the shipped checks that are in Saved as copies
	copied []Check

	// said is what the agent set: Untestable or Open, else empty.
	said Status

	// asked: a question about it waits for the user
	asked bool
}

func (it *Item) update() {
	switch {
	case it.said != "":
		it.Status = it.said
	case len(it.Drafts) > 0: // not settled, whatever else covers it
		it.Status = Drafted
	case len(it.Saved) > 0 && !slices.ContainsFunc(it.Shipped, func(c Check) bool { return !slices.Contains(it.copied, c) }):
		it.Status = Saved
	case len(it.Shipped) > 0:
		it.Status = Shipped
	default:
		it.Status = Open
	}
}

// List is the requirements of a conversation. Its zero value is empty and
// ready; it may be used from several goroutines.
type List struct {
	mu    sync.Mutex
	items []*Item
	// unseen are the saved checks that neither passed nor failed on a target
	unseen map[Check]bool
}

// Columns say which columns of a table to take, each by the text of its header
// or, in a table without one, by its number from 1.
type Columns struct {
	// ID may be empty: rows are then named by their number.
	ID, Text string
	More     []string
}

// Loaded is what Load took from a table.
type Loaded struct {
	Added int `json:"added"`
	// NoID and Repeated count the rows without an ID and those with the ID of
	// an earlier one. They are named by their row.
	NoID     int `json:"without_id,omitempty"`
	Repeated int `json:"repeated_id,omitempty"`
	// Skipped are the rows with something in them but no text.
	Skipped []int `json:"rows_without_text,omitempty"`
}

// Load adds the rows of a table. The same source again replaces its rows, unless
// work on them would be lost.
func (l *List) Load(source string, d *document.Document, cols Columns) (Loaded, error) {
	var res Loaded
	if !d.Table {
		return res, errors.New("only a table (.xlsx, .csv, .tsv) can be loaded; it is a text")
	}
	id, text, more, rows, err := columns(d.Rows, cols)
	if err != nil {
		return res, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	var items []*Item
	seen := map[string]bool{}
	for _, it := range l.items {
		if it.Source != source {
			items = append(items, it)
			seen[key(it.ID)] = true
		} else if it.Status != Open || it.said != "" {
			return res, errors.New("it is loaded already and has results; list shows them. A new conversation (/new) starts over")
		}
	}
	at := func(r document.Row, i int) string {
		if i < 0 || i >= len(r.Cells) {
			return ""
		}
		return strings.Join(strings.Fields(r.Cells[i]), " ")
	}
	for _, r := range rows {
		it := &Item{ID: at(r, id), Source: source, Row: r.Number, Status: Open}
		if text < len(r.Cells) {
			it.Text = r.Cells[text]
		}
		if it.Text == "" {
			res.Skipped = append(res.Skipped, r.Number)
			continue
		}
		if len(it.ID) > maxID {
			return res, fmt.Errorf("row %d has an ID of over %d characters: is it the right column?", r.Number, maxID)
		}
		row := "row " + strconv.Itoa(r.Number)
		if it.ID == "" {
			it.ID = row
			if id >= 0 {
				res.NoID++
			}
		} else if seen[key(it.ID)] {
			it.ID += " (" + row + ")"
			res.Repeated++
		}
		if seen[key(it.ID)] { // the same row of another source
			it.ID += " in " + source
		}
		seen[key(it.ID)] = true
		for name, i := range more {
			if v := at(r, i); v != "" {
				if it.More == nil {
					it.More = map[string]string{}
				}
				it.More[name] = v
			}
		}
		items = append(items, it)
		res.Added++
		if len(items) > MaxItems {
			return res, fmt.Errorf("there are over %d requirements", MaxItems)
		}
	}
	if res.Added == 0 {
		return res, errors.New("no row has a text in that column")
	}
	l.items = items
	return res, nil
}

func key(id string) string { return strings.ToLower(strings.Join(strings.Fields(id), " ")) }

// columns finds the columns, and the rows below their header.
func columns(rows []document.Row, cols Columns) (id, text int, more map[string]int, body []document.Row, err error) {
	if strings.TrimSpace(cols.Text) == "" {
		return 0, 0, nil, nil, errors.New("text is required: the column with the requirements")
	}
	names := append([]string{cols.Text, cols.ID}, cols.More...)
	more = map[string]int{}

	// numbers: there is no header
	byNumber := make([]int, len(names))
	numbers := true
	for j, name := range names {
		n, err := strconv.Atoi(strings.TrimSpace(name))
		byNumber[j] = n - 1
		numbers = numbers && (strings.TrimSpace(name) == "" || (err == nil && n > 0))
	}
	if numbers {
		for j, name := range cols.More {
			if byNumber[j+2] >= 0 {
				more[name] = byNumber[j+2]
			}
		}
		return byNumber[1], byNumber[0], more, rows, nil
	}

	best, missing := 0, ""
	for i := range min(len(rows), headerRows) {
		found, header := make([]int, len(names)), false
		n, lacks := 0, ""
		for j, name := range names {
			if found[j] = -1; strings.TrimSpace(name) == "" {
				continue
			}
			for c, cell := range rows[i].Cells {
				if key(cell) != key(name) {
					continue
				}
				if found[j] >= 0 {
					return 0, 0, nil, nil, fmt.Errorf("two columns are named %q in row %d", name, rows[i].Number)
				}
				found[j], header = c, true
			}
			if found[j] >= 0 {
				n++
			} else if lacks == "" {
				lacks = name
			}
		}
		if header && lacks == "" {
			for j, name := range cols.More {
				if found[j+2] >= 0 {
					more[name] = found[j+2]
				}
			}
			return found[1], found[0], more, rows[i+1:], nil
		}
		if n > best {
			best, missing = n, lacks
		}
	}
	if best > 0 {
		return 0, 0, nil, nil, fmt.Errorf("no column is named %q", missing)
	}
	return 0, 0, nil, nil, fmt.Errorf("no column has the name %q in the first %d rows", cols.Text, headerRows)
}

// Clear empties the list.
func (l *List) Clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.items = nil
}

// Counts are how many requirements have each status.
type Counts struct {
	Total int
	By    map[Status]int
}

// String is the counts in words.
func (c Counts) String() string {
	parts := []string{}
	for _, s := range []struct {
		status Status
		words  string
	}{
		{Saved, "covered by a saved policy"}, {Shipped, "by shipped checks not saved in it"}, {Drafted, "by new checks not saved yet"},
		{Untestable, "not testable"}, {Open, "open"},
	} {
		if n := c.By[s.status]; n > 0 || s.status == Open {
			parts = append(parts, fmt.Sprintf("%d %s", n, s.words))
		}
	}
	return fmt.Sprintf("%d requirements: %s", c.Total, strings.Join(parts, ", "))
}

// Counts counts them.
func (l *List) Counts() Counts {
	l.mu.Lock()
	defer l.mu.Unlock()
	c := Counts{Total: len(l.items), By: map[Status]int{}}
	for _, it := range l.items {
		c.By[it.Status]++
	}
	return c
}

// Items are the requirements with this status, all when empty, that have all
// words of query. Open ones nobody has said anything about come first.
func (l *List) Items(status Status, query string) []Item {
	l.mu.Lock()
	defer l.mu.Unlock()
	words := strings.Fields(strings.ToLower(query))
	var out, later []Item
	for _, it := range l.items {
		text := it.ID + " " + it.Text
		for _, v := range it.More {
			text += " " + v
		}
		text = strings.ToLower(text)
		if (status != "" && it.Status != status) ||
			slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) }) {
			continue
		}
		c := *it
		c.Shipped, c.Saved, c.Drafts, c.More = slices.Clone(it.Shipped), slices.Clone(it.Saved), slices.Clone(it.Drafts), maps.Clone(it.More)
		if status == Open && it.said == Open {
			later = append(later, c)
		} else {
			out = append(out, c)
		}
	}
	return append(out, later...)
}

// find are the items with these IDs, or an error that names the unknown ones.
func (l *List) find(ids []string) ([]*Item, error) {
	byID := map[string]*Item{}
	for _, it := range l.items {
		byID[key(it.ID)] = it
	}
	var out []*Item
	var unknown []string
	for _, id := range ids {
		if it := byID[key(id)]; it != nil {
			out = append(out, it)
		} else {
			unknown = append(unknown, id)
		}
	}
	if len(unknown) > 0 {
		return nil, fmt.Errorf("no requirement has the ID %s", strings.Join(unknown, ", "))
	}
	return out, nil
}

// Known tells whether these IDs are in the list, or which are not. An empty list
// knows all: the user gave their requirements in the chat. One with a question
// that waits for the user is refused.
func (l *List) Known(ids []string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.items) == 0 {
		return nil
	}
	items, err := l.find(ids)
	if err != nil {
		return err
	}
	var asked []string
	for _, it := range items {
		if it.asked {
			asked = append(asked, it.ID)
		}
	}
	if len(asked) > 0 {
		return fmt.Errorf("the user has not answered the question about %s yet: write the check after that", strings.Join(asked, ", "))
	}
	return nil
}

// Ask leaves requirements open with a question to the user and the answer the
// agent recommends. It returns them as they were. Until Answered, Known refuses
// them: a check would settle what the user is being asked.
func (l *List) Ask(ids []string, question, recommend string) ([]Item, error) {
	if len(ids) == 0 {
		return nil, errors.New("ids is required")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	items, err := l.find(ids)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		if it.asked {
			return nil, fmt.Errorf("a question about %s waits for the user already", it.ID)
		}
	}
	var out []Item
	for _, it := range items {
		c := *it
		c.Drafts = slices.Clone(it.Drafts)
		out = append(out, c)
		it.said, it.Reason, it.Shipped, it.copied, it.impact = Open, question+"\nRecommended: "+recommend, nil, nil, 0
		it.asked = true
		it.update()
	}
	return out, nil
}

// Unask undoes Ask when the user could not be asked: each requirement is again
// what it was in before, as Ask returned it, with the checks and reason it had.
func (l *List) Unask(before []Item) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, b := range before {
		items, _ := l.find([]string{b.ID})
		for _, it := range items {
			it.said, it.Reason, it.Shipped, it.copied, it.impact = b.said, b.Reason, b.Shipped, b.copied, b.impact
			it.asked = false
			it.update()
		}
	}
}

// Answered records that the user answered the question about these. They stay
// open until a check covers them.
func (l *List) Answered(ids []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	items, _ := l.find(ids)
	for _, it := range items {
		it.asked = false
	}
}

// Set records what became of requirements: Shipped with its checks, or
// Untestable or Open with a reason. Of an unknown ID nothing is recorded. The
// other statuses follow from the checks the user saves. impact is the severity
// the user gave them, for shipped checks; 0 when they gave none.
func (l *List) Set(ids []string, status Status, checks []Check, impact int, reason string) error {
	if len(ids) == 0 {
		return errors.New("ids is required")
	}
	reason = strings.TrimSpace(reason)
	switch {
	case status == Shipped && len(checks) == 0:
		return errors.New("name the shipped checks that cover it, by uid")
	case impact < 0 || impact > 100:
		return errors.New("impact is 1 to 100")
	case status == Untestable && reason == "":
		return errors.New("give a reason: the user reads it")
	case status != Shipped && status != Untestable && status != Open:
		return errors.New("set a requirement to shipped, untestable or open; draft_check with its ID covers it with a new check")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	items, err := l.find(ids)
	if err != nil {
		return err
	}
	for _, it := range items {
		if it.asked {
			return fmt.Errorf("the user has not answered the question about %s yet", it.ID)
		}
	}
	for _, it := range items {
		it.said, it.Reason, it.Shipped, it.impact = status, reason, nil, 0
		if status == Shipped {
			it.said, it.Shipped, it.impact = "", slices.Clone(checks), impact
		}
		it.copied = slices.DeleteFunc(it.copied, func(c Check) bool { return !slices.Contains(it.Shipped, c) })
		it.update()
	}
	return nil
}

// Draft records a new check that waits to be saved, and the requirements it
// covers. It replaces a waiting one with the same title.
func (l *List) Draft(title string, ids []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.drop(title)
	for _, id := range ids {
		if items, err := l.find([]string{id}); err == nil && !slices.Contains(items[0].Drafts, title) {
			it := items[0]
			it.said, it.Reason = "", ""
			it.Drafts = append(it.Drafts, title)
			it.update()
		}
	}
}

// Save records that the waiting check with this title is saved. A requirement it
// covers is testable, whatever was said while the check waited. One that was set
// to open stays so: the check may cover a part of it.
func (l *List) Save(title string, c Check, tried bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.unseen == nil {
		l.unseen = map[Check]bool{}
	}
	l.unseen[c] = !tried
	for _, it := range l.drop(title) {
		it.Saved = append(it.Saved, c)
		if it.said == Untestable {
			it.said, it.Reason = "", ""
		}
		it.update()
	}
}

// ShippedChecks are the shipped checks that cover a requirement and were not
// copied to a saved policy, each with the IDs of those it covers, in the order
// of the list.
func (l *List) ShippedChecks() []Covers {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Covers
	for _, it := range l.items {
		for _, c := range it.Shipped {
			if slices.Contains(it.copied, c) {
				continue
			}
			i := slices.IndexFunc(out, func(o Covers) bool { return o.Check == c })
			if i < 0 {
				i = len(out)
				out = append(out, Covers{Check: c})
			}
			if !slices.Contains(out[i].IDs, it.ID) {
				out[i].IDs = append(out[i].IDs, it.ID)
			}
			out[i].Impact = max(out[i].Impact, it.impact)
		}
	}
	return out
}

// Covers is a check and the requirements it covers.
type Covers struct {
	Check
	IDs []string
	// Impact is the highest of the requirements that have one, else 0.
	Impact int
}

// SaveCopy records that a shipped check was copied to a policy file, as c.
func (l *List) SaveCopy(from, c Check) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, it := range l.items {
		if !slices.Contains(it.Shipped, from) || slices.Contains(it.copied, from) {
			continue
		}
		it.copied = append(it.copied, from)
		if !slices.Contains(it.Saved, c) {
			it.Saved = append(it.Saved, c)
		}
		it.update()
	}
}

// Drop records that the waiting check with this title is not saved.
func (l *List) Drop(title string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.drop(title)
}

// drop takes a waiting check away and returns the items that had it.
func (l *List) drop(title string) []*Item {
	var out []*Item
	for _, it := range l.items {
		if i := slices.Index(it.Drafts, title); i >= 0 {
			it.Drafts = slices.Delete(it.Drafts, i, i+1)
			it.update()
			out = append(out, it)
		}
	}
	return out
}
