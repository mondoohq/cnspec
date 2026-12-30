// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package mqlshell

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
)

// errFull stops encodeCapped.
var errFull = errors.New("full")

// encodeCapped is v as JSON, as json.Marshal writes it, but it stops once
// past max bytes: a result of a million rows is not encoded whole only to
// be cut. more tells whether it stopped before the end.
func encodeCapped(v any, max int) (data []byte, more bool, err error) {
	var b bytes.Buffer
	err = encodeTo(&b, v, max)
	if errors.Is(err, errFull) {
		return b.Bytes(), true, nil
	}
	return b.Bytes(), false, err
}

func encodeTo(b *bytes.Buffer, v any, max int) error {
	if b.Len() > max {
		return errFull
	}
	switch x := v.(type) {
	case map[string]any:
		if x == nil {
			b.WriteString("null")
			return nil
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := encodeTo(b, k, max); err != nil {
				return err
			}
			b.WriteByte(':')
			if err := encodeTo(b, x[k], max); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	case []any:
		if x == nil {
			b.WriteString("null")
			return nil
		}
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := encodeTo(b, e, max); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	default: // a plain value, or anything else json knows
		data, err := json.Marshal(x)
		if err != nil {
			return err
		}
		b.Write(data)
	}
	return nil
}
