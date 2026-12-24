// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scanwarnings

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDedupeAndCap(t *testing.T) {
	t.Run("empty input returns nil", func(t *testing.T) {
		assert.Nil(t, DedupeAndCap(nil))
	})

	t.Run("nil errors are skipped", func(t *testing.T) {
		out := DedupeAndCap([]error{nil, nil})
		assert.Empty(t, out)
	})

	t.Run("duplicate messages collapse to one", func(t *testing.T) {
		errs := []error{
			errors.New("the 'os' provider crashed: connection refused"),
			errors.New("the 'os' provider crashed: connection refused"),
			errors.New("the 'aws' provider crashed: EOF"),
		}
		out := DedupeAndCap(errs)
		assert.ElementsMatch(t, []string{
			"the 'os' provider crashed: connection refused",
			"the 'aws' provider crashed: EOF",
		}, out)
	})

	t.Run("count is capped", func(t *testing.T) {
		errs := make([]error, 0, Max+10)
		for i := range Max + 10 {
			errs = append(errs, fmt.Errorf("distinct crash #%d", i))
		}
		out := DedupeAndCap(errs)
		assert.Len(t, out, Max)
	})

	t.Run("message length is capped", func(t *testing.T) {
		long := strings.Repeat("x", MaxLen+500)
		out := DedupeAndCap([]error{errors.New(long)})
		require.Len(t, out, 1)
		assert.Len(t, out[0], MaxLen)
	})

	t.Run("truncation never splits a multi-byte character", func(t *testing.T) {
		// "ü" is 2 bytes; MaxLen-1 ASCII bytes followed by "ü" puts the byte
		// cut in the middle of it.
		msg := strings.Repeat("x", MaxLen-1) + "ü" + strings.Repeat("y", 10)
		out := DedupeAndCap([]error{errors.New(msg)})
		require.Len(t, out, 1)
		assert.True(t, utf8.ValidString(out[0]), "truncated message must be valid UTF-8")
		assert.LessOrEqual(t, len(out[0]), MaxLen)
		assert.Equal(t, strings.Repeat("x", MaxLen-1), out[0])
	})
}

func TestDedupeAndCap_LeavesOutCredentials(t *testing.T) {
	for in, want := range map[string]string{
		"the 'os' provider crashed (resource=user, field=name): EOF":              "",
		"the 'os' provider crashed (resource=secret, field=token): missing token": "",
		"cannot read token: unexpected EOF":                                       "cannot read token: <redacted> EOF",
		"dial https://user:s3cret@host/a?sig=s3cret failed":                       "dial https://<redacted>@host/a?<redacted> failed",
		`get "https://host/a?sig=s3cret": EOF`:                                    `get "https://host/a?<redacted>": EOF`,
		"Authorization: Bearer s3cret.s3cret":                                     "Authorization: Bearer <redacted>",
		"password=s3cret, retry":                                                  "password=<redacted>, retry",
		`{"api_key": "s3cret s3cret", "a": 1}`:                                    `{"api_key": <redacted>, "a": 1}`,
		"run cmd --password s3cret --verbose":                                     "run cmd --password <redacted> --verbose",
		"run cmd -Token 's3cret s3cret' -x":                                       "run cmd -Token <redacted> -x",
		"run cmd --ask-password --verbose":                                        "",
		strings.Repeat("x", MaxLen-14) + " password=s3cret":                       strings.Repeat("x", MaxLen-14) + " password=<red",
	} {
		if want == "" {
			want = in
		}
		assert.Equal(t, []string{want}, DedupeAndCap([]error{errors.New(in)}))
	}
}
