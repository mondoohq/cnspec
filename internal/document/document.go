// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package document reads a file a person wrote, such as a list of requirements,
// as rows of text: tables (.csv, .tsv, .xlsx) and plain text (.md, .txt, policy
// files). The files are not trusted: what a file may take of memory is limited.
package document

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

const (
	// MaxFile is the largest file Read takes.
	MaxFile = 16 << 20
	// maxPart is the largest part of a workbook, unpacked.
	maxPart = 32 << 20
	// maxCells and maxColumns limit a table.
	maxCells   = 500_000
	maxColumns = 256
)

// Row is a row of a table, or a line of a text, which has one cell.
type Row struct {
	// Number is the row's number in the sheet or the line's in the text, from 1.
	Number int
	Cells  []string
}

// Sheet is the name of a sheet of a workbook.
type Sheet struct {
	Name string
	// Hidden tells that Excel does not show the sheet to the user.
	Hidden bool
}

// Document is a file's text. Of a workbook it is one sheet.
type Document struct {
	// Table tells that the rows have cells.
	Table bool
	// Sheets are all sheets of a workbook, and Sheet is the one that was read.
	Sheets []Sheet
	Sheet  string
	// Rows leave out the empty rows of a table.
	Rows []Row
}

// Extensions are the endings of the files Read takes.
var Extensions = []string{".xlsx", ".csv", ".tsv", ".md", ".txt", ".mql.yaml", ".mql.yml"}

// Supported tells whether Read takes a file with this name, or why not.
func Supported(name string) error {
	name = strings.ToLower(name)
	for _, ext := range Extensions {
		if strings.HasSuffix(name, ext) {
			return nil
		}
	}
	if strings.HasSuffix(name, ".xls") || strings.HasSuffix(name, ".xlsm") || strings.HasSuffix(name, ".xlsb") {
		return errors.New("only .xlsx workbooks can be read: save it as .xlsx or .csv in Excel")
	}
	return fmt.Errorf("only these files can be read: %s", strings.Join(Extensions, ", "))
}

// Read reads the file at path; sheet picks a workbook's sheet, the first one
// that shows when empty.
func Read(path, sheet string) (*Document, error) {
	if err := Supported(path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, errors.New("it is not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFile {
		return nil, fmt.Errorf("the file is over %d MB", MaxFile>>20)
	}
	lower := strings.ToLower(path)
	if strings.HasSuffix(lower, ".xlsx") {
		return readWorkbook(data, sheet)
	}
	if sheet != "" {
		return nil, errors.New("only a workbook has sheets")
	}
	text, err := decode(data)
	if err != nil {
		return nil, err
	}
	switch {
	case strings.HasSuffix(lower, ".tsv"):
		return readTable(text, '\t')
	case strings.HasSuffix(lower, ".csv"):
		return readTable(text, delimiter(text))
	}
	d := &Document{}
	for line := range strings.Lines(text) {
		d.Rows = append(d.Rows, Row{Number: len(d.Rows) + 1, Cells: []string{strings.TrimRight(line, "\r\n")}})
		if len(d.Rows) > maxCells {
			return nil, tooMany()
		}
	}
	return d, nil
}

func tooMany() error { return fmt.Errorf("it has more than %d cells", maxCells) }

// decode is a text file as UTF-8. Excel writes CSV as UTF-8 with a mark, as
// UTF-16, or in the Windows code page.
func decode(data []byte) (string, error) {
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}), bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		out, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder().Bytes(data)
		return string(out), err
	case bytes.IndexByte(data, 0) >= 0:
		return "", errors.New("it is not a text file")
	case utf8.Valid(data):
		return string(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))), nil
	}
	out, err := charmap.Windows1252.NewDecoder().Bytes(data)
	return string(out), err
}

// delimiter is the one the first line has most of, outside quotes: Excel
// writes a semicolon where the comma is the decimal separator.
func delimiter(text string) rune {
	count := map[rune]int{}
	quoted := false
	for _, r := range text {
		if r == '"' {
			quoted = !quoted
		}
		if quoted {
			continue
		}
		if r == '\n' && len(count) > 0 {
			break
		}
		if r == ',' || r == ';' || r == '\t' {
			count[r]++
		}
	}
	best := ','
	for _, r := range ";\t" {
		if count[r] > count[best] {
			best = r
		}
	}
	return best
}

func readTable(text string, comma rune) (*Document, error) {
	r := csv.NewReader(strings.NewReader(text))
	r.Comma, r.FieldsPerRecord, r.LazyQuotes = comma, -1, true
	d := &Document{Table: true}
	cells := 0
	for n := 1; ; n++ {
		// The reader skips blank lines; a spreadsheet shows them as rows.
		rest := text[r.InputOffset():]
		for {
			after, blank := strings.CutPrefix(rest, "\n")
			if !blank {
				after, blank = strings.CutPrefix(rest, "\r\n")
			}
			if !blank {
				break
			}
			rest = after
			n++
		}
		rec, err := r.Read()
		if err == io.EOF {
			return d, nil
		}
		if err != nil {
			return nil, err
		}
		if cells += len(rec); cells > maxCells {
			return nil, tooMany()
		}
		d.add(n, rec)
	}
}

// add adds a table's row without the empty cells at its end, unless it is
// empty.
func (d *Document) add(n int, cells []string) {
	last := 0
	for i, c := range cells {
		if cells[i] = strings.TrimSpace(c); cells[i] != "" {
			last = i + 1
		}
	}
	if last > 0 {
		d.Rows = append(d.Rows, Row{Number: n, Cells: cells[:min(last, maxColumns)]})
	}
}
