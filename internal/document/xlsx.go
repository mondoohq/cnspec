// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package document

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
)

// An .xlsx file is a zip file with XML parts: xl/workbook.xml names the
// sheets, its relationships say which part each sheet is, and cells refer to
// their text in xl/sharedStrings.xml. Only the text is read. A formula gives the
// value Excel stored for it, and a date is the number Excel stores.

// maxRow is the last row Excel has.
const maxRow = 1 << 20

// workbook reads the parts of an .xlsx file.
type workbook struct{ zip *zip.Reader }

// part walks the elements with this name in a part.
func (w workbook) part(name, element string, visit func(*xml.Decoder, xml.StartElement) error) error {
	f, err := w.zip.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	lr := &io.LimitedReader{R: f, N: maxPart + 1}
	dec := xml.NewDecoder(lr)
	for {
		tok, err := dec.Token()
		if err == nil {
			if el, ok := tok.(xml.StartElement); ok && el.Name.Local == element {
				err = visit(dec, el)
			}
		}
		switch {
		case lr.N <= 0:
			return fmt.Errorf("%s is over %d MB unpacked", name, maxPart>>20)
		case err == io.EOF:
			return nil
		case err != nil:
			return fmt.Errorf("%s: %w", name, err)
		}
	}
}

// richText is text in one piece, or in several with formats of their own.
type richText struct {
	Text string `xml:"t"`
	Runs []struct {
		Text string `xml:"t"`
	} `xml:"r"`
}

func (t richText) String() string {
	var b strings.Builder
	b.WriteString(t.Text)
	for _, r := range t.Runs {
		b.WriteString(r.Text)
	}
	return strings.ReplaceAll(b.String(), "_x000D_", "")
}

func readWorkbook(data []byte, want string) (*Document, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		if bytes.HasPrefix(data, []byte{0xd0, 0xcf, 0x11, 0xe0}) {
			return nil, errors.New("the workbook has a password or is in the old .xls format: save it as .xlsx without a password, or as .csv")
		}
		return nil, fmt.Errorf("it is not an .xlsx workbook: %w", err)
	}
	w := workbook{z}
	d := &Document{Table: true}

	var ids []string
	err = w.part("xl/workbook.xml", "sheet", func(dec *xml.Decoder, el xml.StartElement) error {
		var s struct {
			Name  string `xml:"name,attr"`
			State string `xml:"state,attr"`
			ID    string `xml:"id,attr"`
		}
		if err := dec.DecodeElement(&s, &el); err != nil {
			return err
		}
		d.Sheets, ids = append(d.Sheets, Sheet{Name: s.Name, Hidden: s.State != "" && s.State != "visible"}), append(ids, s.ID)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("it is not an .xlsx workbook: %w", err)
	}
	pick := slices.IndexFunc(d.Sheets, func(s Sheet) bool {
		return (want == "" && !s.Hidden) || (want != "" && strings.EqualFold(s.Name, want))
	})
	if pick < 0 && want == "" {
		return nil, errors.New("the workbook shows no sheet")
	}
	if pick < 0 {
		names := []string{}
		for _, s := range d.Sheets {
			names = append(names, s.Name)
		}
		return nil, fmt.Errorf("no sheet %q; there are: %s", want, strings.Join(names, ", "))
	}
	d.Sheet = d.Sheets[pick].Name

	target := ""
	err = w.part("xl/_rels/workbook.xml.rels", "Relationship", func(dec *xml.Decoder, el xml.StartElement) error {
		var r struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		}
		if err := dec.DecodeElement(&r, &el); err != nil {
			return err
		}
		if r.ID == ids[pick] {
			target = r.Target
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if rooted, ok := strings.CutPrefix(target, "/"); ok {
		target = rooted
	} else {
		target = path.Join("xl", target)
	}

	var shared []string
	err = w.part("xl/sharedStrings.xml", "si", func(dec *xml.Decoder, el xml.StartElement) error {
		var t richText
		if err := dec.DecodeElement(&t, &el); err != nil {
			return err
		}
		shared = append(shared, t.String())
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) { // a workbook of numbers has none
		return nil, err
	}
	return d, w.rows(d, target, shared)
}

// rows reads a sheet's rows into d.
func (w workbook) rows(d *Document, name string, shared []string) error {
	cells := 0
	last := 0
	return w.part(name, "row", func(dec *xml.Decoder, el xml.StartElement) error {
		last++ // a row without a number follows the one before
		for _, a := range el.Attr {
			if a.Name.Local == "r" {
				// only upwards: pages are read by number
				if n, err := strconv.Atoi(a.Value); err == nil && n > last && n <= maxRow {
					last = n
				}
			}
		}
		var row []string
		at := 0
		for {
			tok, err := dec.Token()
			if err != nil {
				return err
			}
			switch t := tok.(type) {
			case xml.EndElement: // of the row: DecodeElement took the cells'
				d.add(last, row)
				return nil
			case xml.StartElement:
				var c struct {
					Ref    string   `xml:"r,attr"`
					Type   string   `xml:"t,attr"`
					Value  string   `xml:"v"`
					Inline richText `xml:"is"`
				}
				if err := dec.DecodeElement(&c, &t); err != nil {
					return err
				}
				if cells++; cells > maxCells {
					return tooMany()
				}
				if n := column(c.Ref); n >= 0 {
					at = n
				}
				text := c.Value
				switch c.Type {
				case "s":
					i, err := strconv.Atoi(strings.TrimSpace(c.Value))
					if err != nil || i < 0 || i >= len(shared) {
						return fmt.Errorf("cell %s has no text", c.Ref)
					}
					text = shared[i]
				case "inlineStr":
					text = c.Inline.String()
				case "b":
					text = map[string]string{"0": "FALSE", "1": "TRUE"}[c.Value]
				}
				if at < maxColumns && text != "" {
					for len(row) <= at {
						row = append(row, "")
					}
					row[at] = text
				}
				at++
			}
		}
	})
}

// column is the index of a cell's column, 1 for "B7"; -1 without one.
func column(ref string) int {
	n := 0
	for _, r := range ref {
		if r < 'A' || r > 'Z' || n > maxColumns {
			break
		}
		n = n*26 + int(r-'A') + 1
	}
	return n - 1
}
