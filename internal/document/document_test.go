// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package document

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func write(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(p, data, 0o600))
	return p
}

func TestReadText(t *testing.T) {
	d, err := Read(write(t, "Team.MD", []byte("# Rules\r\n\nNo telnet")), "")
	require.NoError(t, err)
	assert.Equal(t, &Document{Rows: []Row{{1, []string{"# Rules"}}, {2, []string{""}}, {3, []string{"No telnet"}}}}, d)
}

func TestReadCSV(t *testing.T) {
	want := []Row{{1, []string{"ID", "Text"}}, {2, []string{"1", "Über, all;\nhosts"}}, {4, []string{"", "x"}}}
	for name, data := range map[string]string{
		"comma":        "ID,Text,\n1,\"Über, all;\nhosts\"\n,,\n,x\n",
		"semicolon":    "ID;Text;;\r\n1;\"Über, all;\nhosts\"\r\n;;\r\n;x\r\n",
		"with a mark":  "\xef\xbb\xbfID,Text\n1,\"Über, all;\nhosts\"\n,\n,x\n",
		"windows-1252": "ID;Text\n1;\"\xdcber, all;\nhosts\"\n;\n;x\n",
	} {
		d, err := Read(write(t, "r.csv", []byte(data)), "")
		require.NoError(t, err, name)
		assert.Equal(t, want, d.Rows, name)
	}
	// blank lines are rows, lines within a cell are not
	for _, end := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("\n\nID,Text\n\n1,\"a\n\nb\"\n\n\n2,c", "\n", end)
		d, err := Read(write(t, "r.csv", []byte(text)), "")
		require.NoError(t, err)
		assert.Equal(t, []Row{{3, []string{"ID", "Text"}}, {5, []string{"1", "a\n\nb"}}, {8, []string{"2", "c"}}}, d.Rows)
	}
	utf16 := []byte{0xff, 0xfe}
	for _, r := range "ID\tText\n1\tÜ" {
		utf16 = append(utf16, byte(r), byte(r>>8))
	}
	d, err := Read(write(t, "r.csv", utf16), "")
	require.NoError(t, err)
	assert.Equal(t, []Row{{1, []string{"ID", "Text"}}, {2, []string{"1", "Ü"}}}, d.Rows)
	d, err = Read(write(t, "r.tsv", []byte("a,b\tc\n")), "")
	require.NoError(t, err)
	assert.Equal(t, []string{"a,b", "c"}, d.Rows[0].Cells)

	_, err = Read(write(t, "r.csv", []byte(strings.Repeat(",\n", maxCells))), "")
	assert.ErrorContains(t, err, "cells")
}

func TestReadRefuses(t *testing.T) {
	for name, want := range map[string]string{
		"id_rsa": "only these", ".env": "only these", "deploy.yaml": "only these", "old.xls": "save it as .xlsx", "m.xlsm": "save it as .xlsx",
	} {
		_, err := Read(write(t, name, []byte("x")), "")
		assert.ErrorContains(t, err, want, name)
	}
	_, err := Read(write(t, "b.txt", []byte("a\x00b")), "")
	assert.ErrorContains(t, err, "not a text file")
	_, err = Read(write(t, "b.txt", make([]byte, MaxFile+1)), "")
	assert.ErrorContains(t, err, "over 16 MB")
	dir := filepath.Join(t.TempDir(), "d.txt")
	require.NoError(t, os.Mkdir(dir, 0o700))
	_, err = Read(dir, "")
	assert.ErrorContains(t, err, "regular file")
	_, err = Read(write(t, "r.csv", []byte("a")), "Controls")
	assert.ErrorContains(t, err, "only a workbook")
}

// Synthetic: the parts of a workbook, with what different programs write.
func testWorkbook(t *testing.T, parts map[string]io.Reader) string {
	t.Helper()
	const rel = `<Relationship Id="%" Target="`
	all := map[string]io.Reader{
		"xl/workbook.xml": strings.NewReader(`<workbook xmlns="x" xmlns:r="y"><sheets>
			<sheet name="Lists" sheetId="1" state="hidden" r:id="a"/><sheet name="Controls" sheetId="2" r:id="b"/><sheet name="Notes" sheetId="3" r:id="c"/></sheets></workbook>`),
		"xl/_rels/workbook.xml.rels": strings.NewReader(`<Relationships>` + strings.ReplaceAll(rel, "%", "a") + `worksheets/sheet1.xml"/>` +
			strings.ReplaceAll(rel, "%", "b") + `/xl/worksheets/sheet2.xml"/>` + strings.ReplaceAll(rel, "%", "c") + `worksheets/sheet3.xml"/></Relationships>`),
		"xl/sharedStrings.xml": strings.NewReader(`<sst><si><t>ID</t></si><si><r><t xml:space="preserve">Root </t></r><r><rPr><b/></rPr><t>login</t></r><rPh><t>reading aid</t></rPh></si></sst>`),
		"xl/worksheets/sheet2.xml": strings.NewReader(`<worksheet><cols><col min="1"/></cols><sheetData>
			<row r="2"><c r="A2" t="s"><v>0</v></c><c r="B2" t="inlineStr"><is><t>Text</t></is></c></row>
			<row r="3"/><row r="5"><c r="A5"><v>7</v></c><c r="C5" t="s"><v>1</v></c><c r="D5" t="b"><v>1</v></c><c r="E5" t="str"><f>A1&amp;"x"</f><v>done</v></c><c r="F5" s="3"/></row>
			<row><c><v>8</v></c><c t="e"><v>#N/A</v></c></row></sheetData></worksheet>`),
		"xl/worksheets/sheet3.xml": strings.NewReader(`<worksheet><sheetData/></worksheet>`),
	}
	for n, r := range parts {
		all[n] = r
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, r := range all {
		if r == nil {
			continue
		}
		w, err := z.Create(n)
		require.NoError(t, err)
		_, err = io.Copy(w, r)
		require.NoError(t, err)
	}
	require.NoError(t, z.Close())
	return write(t, "r.xlsx", b.Bytes())
}

func TestReadWorkbook(t *testing.T) {
	p := testWorkbook(t, nil)
	d, err := Read(p, "")
	require.NoError(t, err)
	assert.Equal(t, &Document{
		Table: true, Sheet: "Controls", Sheets: []Sheet{{"Lists", true}, {"Controls", false}, {"Notes", false}},
		Rows: []Row{{2, []string{"ID", "Text"}}, {5, []string{"7", "", "Root login", "TRUE", "done"}}, {6, []string{"8", "#N/A"}}},
	}, d, "the first sheet that shows")

	d, err = Read(p, "notes")
	require.NoError(t, err)
	assert.Empty(t, d.Rows)
	_, err = Read(p, "Nope")
	assert.ErrorContains(t, err, `no sheet "Nope"; there are: Lists, Controls, Notes`)
}

func TestReadWorkbookRefuses(t *testing.T) {
	const sheet = "xl/worksheets/sheet2.xml"
	row := func(s string) io.Reader {
		return strings.NewReader("<worksheet><sheetData><row>" + s + "</row></sheetData></worksheet>")
	}
	for want, parts := range map[string]map[string]io.Reader{
		"over 32 MB unpacked": {sheet: io.MultiReader(strings.NewReader("<worksheet>"), io.LimitReader(spaces{}, maxPart))},
		"has no text":         {sheet: row(`<c t="s"><v>99</v></c>`)},
		"cells":               {sheet: row(strings.Repeat("<c/>", maxCells+1))},
		"syntax error":        {sheet: strings.NewReader("<worksheet><row><c></row>")},
		"not an .xlsx":        {"xl/workbook.xml": nil},
		"shows no sheet":      {"xl/workbook.xml": strings.NewReader("<workbook/>")},
	} {
		_, err := Read(testWorkbook(t, parts), "")
		assert.ErrorContains(t, err, want)
	}
	_, err := Read(write(t, "p.xlsx", []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1")), "")
	assert.ErrorContains(t, err, "has a password")

	// a column far out is left out, and takes no memory
	d, err := Read(testWorkbook(t, map[string]io.Reader{sheet: row(`<c r="A1"><v>1</v></c><c r="ZZZZZZZZZZZZZZZZ1"><v>2</v></c>`)}), "")
	require.NoError(t, err)
	assert.Equal(t, []string{"1"}, d.Rows[0].Cells)
}

// Synthetic: rows out of order; Excel writes them in order.
func TestReadWorkbookRowNumbers(t *testing.T) {
	d, err := Read(testWorkbook(t, map[string]io.Reader{"xl/worksheets/sheet2.xml": strings.NewReader(
		`<worksheet><row r="5"><c><v>a</v></c></row><row r="3"><c><v>b</v></c></row><row r="99999999999"><c><v>c</v></c></row></worksheet>`)}), "")
	require.NoError(t, err)
	assert.Equal(t, []Row{{5, []string{"a"}}, {6, []string{"b"}}, {7, []string{"c"}}}, d.Rows)
}

type spaces struct{}

func (spaces) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	return len(p), nil
}
