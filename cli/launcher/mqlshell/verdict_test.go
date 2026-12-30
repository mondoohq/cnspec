// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package mqlshell

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
	"go.mondoo.com/mql/types"
)

// The verdict is the score a scan gives the check. Synthetic queries on the
// recorded Linux host of the mql test kit.
func TestVerdictOf(t *testing.T) {
	x := testutils.InitTester(testutils.LinuxMock())
	for src, want := range map[string]Verdict{
		`users.any(name == "root")`:                                         Pass,
		`users.none(name == "root")`:                                        Fail,
		"users.any(name == \"root\")\nusers.length == 0":                    Fail,
		"users.length\nusers.any(name == \"root\")":                         Pass, // a value counts for nothing
		`users.length`:                                                      Skip,
		`users.where(name == "root")`:                                       Skip,
		`users.where(name == "nobody-here").all(name == "x")`:               Pass, // nothing to fail
		`users.where(name == "root") { uid == 0 }`:                          Pass,
		`users.where(name == "root") { uid == 7 }`:                          Fail,
		`sshd.config.params["NoSuchKey"]`:                                   Skip, // null
		`sshd.config.params["NoSuchKey"] == "no"`:                           Fail,
		`sshd.config.params["NoSuchKey"] != "yes"`:                          Pass,
		`switch { case users.length > 0: score(40); default: score(100); }`: "score 40 of 100",
	} {
		b, err := x.Compile(src)
		require.NoError(t, err, src)
		raw, err := x.ExecuteCode(b, nil)
		require.NoError(t, err, src)
		assert.Equal(t, want, verdictOf(b, raw), src)
	}

	// one statement that cannot be read makes the check an error, as in a scan
	b, err := x.Compile("users.length > 0\nusers.any(name == \"root\")")
	require.NoError(t, err)
	raw, err := x.ExecuteCode(b, nil)
	require.NoError(t, err)
	raw[b.EntrypointChecksums()[1]].Data = &llx.RawData{Type: types.Bool, Error: errors.New("permission denied")}
	assert.Equal(t, Errored, verdictOf(b, raw))
}
