// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// jsonString encodes s as a JSON string. Unlike llx.PrettyPrintString, which is
// made for reading, the result is valid JSON for every s. HTML characters stay
// as they are, as they always did in this output.
func jsonString(s string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	// Encoding a string into a builder cannot fail.
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// jsonWriter writes JSON with the control characters U+007F to U+009F as \u00XX
// escapes. The encoders of the JSON formats escape only those below U+0020, and
// a terminal acts on the others too: U+009B starts a control sequence. In JSON
// these characters occur in strings only, so the decoded values stay the same.
type jsonWriter struct {
	out io.Writer
	// lead is true when the last write ended in 0xC2, the first of the two bytes
	// of U+0080 to U+009F. The byte is held back until the next one is known.
	lead bool
}

const (
	c1Lead = 0xc2 // first byte of U+0080 to U+00BF in UTF-8
	del    = 0x7f
)

func (w *jsonWriter) Write(p []byte) (int, error) {
	if !w.lead && bytes.IndexByte(p, c1Lead) < 0 && bytes.IndexByte(p, del) < 0 {
		return w.out.Write(p)
	}
	buf := make([]byte, 0, len(p)+16)
	for _, c := range p {
		if w.lead {
			w.lead = false
			// After 0xC2 the second byte is the code point.
			if c >= 0x80 && c < 0xa0 {
				buf = fmt.Appendf(buf, "\\u%04x", c)
				continue
			}
			buf = append(buf, c1Lead)
		}
		switch c {
		case c1Lead:
			w.lead = true
		case del:
			buf = append(buf, "\\u007f"...)
		default:
			buf = append(buf, c)
		}
	}
	if _, err := w.out.Write(buf); err != nil {
		return 0, err
	}
	return len(p), nil
}
