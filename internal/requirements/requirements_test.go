// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package requirements

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/document"
)

// table is a table with these rows, numbered from 1; an empty row is left out,
// as document does.
func table(rows ...[]string) *document.Document {
	d := &document.Document{Table: true}
	for i, r := range rows {
		if len(r) > 0 {
			d.Rows = append(d.Rows, document.Row{Number: i + 1, Cells: r})
		}
	}
	return d
}

func ids(items []Item) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.ID)
	}
	return out
}

var controls = table(
	[]string{"Hardening standard"}, nil,
	[]string{"Severity", "Control ID", "Description"},
	[]string{"", "1", ""}, // a heading
	[]string{"High", "1.1", "No root\nlogin over SSH"},
	[]string{"Low", "1.1", "Another one"}, // 1.10 as Excel stores it
	[]string{"", "", "Without an ID"},
	[]string{"High", "1.2", "Staff is trained"},
)

func loaded(t *testing.T) *List {
	t.Helper()
	l := &List{}
	res, err := l.Load("a.xlsx", controls, Columns{ID: "control id", Text: "Description", More: []string{"Severity"}})
	require.NoError(t, err)
	assert.Equal(t, Loaded{Added: 4, NoID: 1, Repeated: 1, Skipped: []int{4}}, res)
	return l
}

func TestLoad(t *testing.T) {
	l := loaded(t)
	items := l.Items("", "")
	assert.Equal(t, []string{"1.1", "1.1 (row 6)", "row 7", "1.2"}, ids(items))
	assert.Equal(t, Item{ID: "1.1", Text: "No root\nlogin over SSH", More: map[string]string{"Severity": "High"}, Source: "a.xlsx", Row: 5, Status: Open}, items[0])
	assert.Equal(t, []string{"1.1"}, ids(l.Items(Open, "HIGH ssh")), "all words, in any column")
	items[0].More["Severity"] = "changed"
	assert.Equal(t, "High", l.Items("", "")[0].More["Severity"], "a copy")

	// other columns while nothing is recorded, then no longer
	_, err := l.Load("a.xlsx", controls, Columns{Text: "Description"})
	require.NoError(t, err)
	assert.Equal(t, "row 5", l.Items("", "")[0].ID)
	require.NoError(t, l.Set([]string{"row 5"}, Open, nil, 0, "ask"))
	_, err = l.Load("a.xlsx", controls, Columns{ID: "Control ID", Text: "Description"})
	assert.ErrorContains(t, err, "loaded already")

	// another source adds to it, and IDs stay unique
	_, err = l.Load("b.csv", table([]string{"9", "x"}, []string{"", "", "", ""}, []string{"1", "2"}, nil, []string{"", "y"}), Columns{ID: "1", Text: "2"})
	require.NoError(t, err)
	assert.Equal(t, []string{"9", "1", "row 5 in b.csv"}, ids(l.Items("", "")[4:]), "numbers are columns, even where a cell has them")

	l.Clear()
	assert.Zero(t, l.Counts().Total)
}

func TestLoadRefuses(t *testing.T) {
	long := string(make([]byte, maxID+1))
	for want, tc := range map[string]struct {
		d *document.Document
		c Columns
	}{
		"only a table":            {&document.Document{}, Columns{Text: "a"}},
		"text is required":        {controls, Columns{ID: "Control ID"}},
		`no column is named "Id"`: {controls, Columns{ID: "Id", Text: "Description"}},
		`the name "Nope"`:         {controls, Columns{Text: "Nope"}},
		"two columns":             {table([]string{"A", "a"}), Columns{Text: "a"}},
		"right column":            {table([]string{"i", "t"}, []string{long, "x"}), Columns{ID: "i", Text: "t"}},
		"no row has a text":       {table([]string{"i", "t"}, []string{"1"}), Columns{ID: "i", Text: "t"}},
	} {
		l := &List{}
		_, err := l.Load("x", tc.d, tc.c)
		assert.ErrorContains(t, err, want)
		assert.Zero(t, l.Counts().Total)
	}
}

// A requirement counts as covered by a new check only once that is saved, and
// is open again when the user drops it.
func TestStatus(t *testing.T) {
	l := loaded(t)
	status := func(id string) Status {
		for _, it := range l.Items("", "") {
			if it.ID == id {
				return it.Status
			}
		}
		return ""
	}
	l.Draft("SSH", []string{"1.1", "row 7"})
	assert.Equal(t, Drafted, status("1.1"))
	l.Draft("SSH", []string{"1.1"}) // corrected: it covers one less
	assert.Equal(t, Open, status("row 7"))
	l.Drop("SSH")
	assert.Equal(t, Open, status("1.1"))
	l.Save("SSH", Check{"ssh", "f"}, true)
	assert.Equal(t, Open, status("1.1"), "it no longer waits")

	l.Draft("SSH", []string{"1.1"})
	l.Save("SSH", Check{"ssh", "f.mql.yaml"}, true)
	assert.Equal(t, Saved, status("1.1"))
	l.Draft("SSH too", []string{"1.1"})
	assert.Equal(t, Drafted, status("1.1"), "not settled")
	l.Drop("SSH too")
	assert.Equal(t, Saved, status("1.1"))

	require.NoError(t, l.Set([]string{"1.2", "ROW 7"}, Untestable, nil, 0, "training"))
	assert.Equal(t, "4 requirements: 1 covered by a saved policy, 2 not testable, 1 open", l.Counts().String())
	l.Draft("Trained", []string{"1.2"})
	assert.Equal(t, Drafted, status("1.2"), "it can be tested after all")
	require.NoError(t, l.Set([]string{"row 7"}, Shipped, []Check{{"c", "p"}}, 0, ""))
	assert.Equal(t, Shipped, status("row 7"))

	// said while a check waits: saving it shows that it can be tested, not that
	// all of it is covered
	for said, want := range map[Status]Status{Untestable: Saved, Open: Open} {
		w := loaded(t)
		w.Draft("SSH", []string{"1.1"})
		require.NoError(t, w.Set([]string{"1.1"}, said, nil, 0, "why"))
		w.Save("SSH", Check{"ssh", "f.mql.yaml"}, true)
		assert.Equal(t, want, w.Items("", "1.1")[0].Status, said)
		assert.Equal(t, want == Open, w.Items("", "1.1")[0].Reason != "")
	}

	// what is wrong changes nothing
	for want, err := range map[string]error{
		"the ID 7, 8":     l.Set([]string{"row 7", "7", "8"}, Open, nil, 0, ""),
		"shipped checks":  l.Set([]string{"row 7"}, Shipped, nil, 0, ""),
		"1 to 100":        l.Set([]string{"row 7"}, Shipped, []Check{{"c", "p"}}, 101, ""),
		"give a reason":   l.Set([]string{"row 7"}, Untestable, nil, 0, " "),
		"draft_check":     l.Set([]string{"row 7"}, Saved, nil, 0, ""),
		"ids is required": l.Set(nil, Open, nil, 0, ""),
		"the ID A-1":      l.Known([]string{"1.1", "A-1"}),
	} {
		assert.ErrorContains(t, err, want)
	}
	assert.Equal(t, Shipped, status("row 7"))
	assert.NoError(t, (&List{}).Known([]string{"A-1"}))

	// open ones that wait for something come last
	l = loaded(t)
	require.NoError(t, l.Set([]string{"1.1"}, Open, nil, 0, "which hosts?"))
	_, err := l.Ask([]string{"1.1"}, "which hosts?", "all")
	require.NoError(t, err)
	_, again := l.Ask([]string{"1.1"}, "which hosts?", "all")
	assert.ErrorContains(t, again, "waits for the user already")
	assert.ErrorContains(t, l.Set([]string{"1.1"}, Untestable, nil, 0, "no"), "has not answered")
	l.Answered([]string{"1.1"})
	assert.Equal(t, []string{"1.1 (row 6)", "row 7", "1.2", "1.1"}, ids(l.Items(Open, "")))

	// a question nobody could be asked leaves the row as it was
	l = loaded(t)
	require.NoError(t, l.Set([]string{"row 7"}, Shipped, []Check{{"c", "p"}}, 40, ""))
	before, err := l.Ask([]string{"row 7"}, "which hosts?", "all")
	require.NoError(t, err)
	assert.Equal(t, Open, status("row 7"))
	l.Unask(before)
	assert.Equal(t, Shipped, status("row 7"))
	assert.NoError(t, l.Known([]string{"row 7"}), "no question waits")
	assert.Equal(t, []Check{{"c", "p"}}, l.Items(Shipped, "")[0].Shipped)
}

func TestCoverage(t *testing.T) {
	l := &List{}
	_, err := l.Load("r.csv", table([]string{"A", `=HYPERLINK("x")`}, []string{"B", "two"}, []string{"C", "three"}, []string{"D", "Über"}), Columns{ID: "1", Text: "2"})
	require.NoError(t, err)
	require.NoError(t, l.Set([]string{"A"}, Shipped, []Check{{"s1", "linux"}, {"s2", "linux"}}, 0, ""))
	require.NoError(t, l.Set([]string{"C"}, Untestable, nil, 0, "-training"))
	l.Draft("New", []string{"B"})
	l.Save("New", Check{"new", "team.mql.yaml"}, false)
	l.Draft("Waits", []string{"D"})

	file := filepath.Join(t.TempDir(), "c.csv")
	require.NoError(t, l.Write(file))
	d, err := document.Read(file, "")
	require.NoError(t, err)
	got := [][]string{}
	for _, r := range d.Rows {
		got = append(got, r.Cells)
	}
	assert.Equal(t, [][]string{
		header,
		{"A", `'=HYPERLINK("x")`, "shipped", "s1 (linux)\ns2 (linux)", "", "", "r.csv", "1"},
		{"B", "two", "saved", "", "new (team.mql.yaml)", "Untested, no target gave it a result: new", "r.csv", "2"},
		{"C", "three", "untestable", "", "", "'-training", "r.csv", "3"},
		{"D", "Über", "drafted", "", "not saved: Waits", "", "r.csv", "4"},
	}, got)

	// tried later, saved again under its uid
	l.Draft("New", []string{"B"})
	l.Save("New", Check{"new", "team.mql.yaml"}, true)
	data, err := l.Coverage()
	require.NoError(t, err)
	assert.NotContains(t, string(data), "Untested")

	// corrected while the user saves the first version: that one is untested
	l.Draft("New", []string{"B"})
	l.Draft("New", []string{"B"})
	l.Save("New", Check{"new", "team.mql.yaml"}, false)
	l.Draft("New", []string{"B"})
	data, err = l.Coverage()
	require.NoError(t, err)
	assert.Contains(t, string(data), "Untested, no target gave it a result: new")

	require.NoError(t, l.Write(file), "it replaces a coverage file")
	for name, data := range map[string]string{"own.csv": "ID,Text\n1,x\n", "empty.csv": ""} {
		own := filepath.Join(t.TempDir(), name)
		require.NoError(t, os.WriteFile(own, []byte(data), 0o600))
		assert.ErrorContains(t, l.Write(own), "not a coverage file")
		b, _ := os.ReadFile(own)
		assert.Equal(t, data, string(b))
	}
	link := filepath.Join(t.TempDir(), "l.csv")
	if os.Symlink(file, link) == nil {
		assert.ErrorContains(t, l.Write(link), "regular file")
	}
}

// A row is saved once all shipped checks for it are copied to a policy.
func TestSaveCopy(t *testing.T) {
	l := loaded(t)
	a, b, own := Check{"a", "linux"}, Check{"b", "linux"}, Check{"a", "team.mql.yaml"}
	require.NoError(t, l.Set([]string{"1.1", "1.2"}, Shipped, []Check{a}, 70, ""))
	require.NoError(t, l.Set([]string{"1.2"}, Shipped, []Check{a}, 90, ""))
	require.NoError(t, l.Set([]string{"row 7"}, Shipped, []Check{b, a, a}, 0, ""))
	assert.Equal(t, []Covers{{a, []string{"1.1", "row 7", "1.2"}, 90}, {b, []string{"row 7"}, 0}}, l.ShippedChecks())
	l.SaveCopy(a, own)
	assert.Equal(t, []Covers{{b, []string{"row 7"}, 0}}, l.ShippedChecks())
	assert.Equal(t, 2, l.Counts().By[Saved])
	l.SaveCopy(b, Check{"b", "team.mql.yaml"})
	assert.Equal(t, 3, l.Counts().By[Saved])
	assert.Empty(t, l.ShippedChecks())

	// another check for it is not in the policy yet
	require.NoError(t, l.Set([]string{"1.1"}, Shipped, []Check{b}, 0, ""))
	assert.Equal(t, Shipped, l.Items("", "")[0].Status)
	assert.Len(t, l.ShippedChecks(), 1)
}
