// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package mqlshell

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var updateSummary = os.Getenv("UPDATE_GOLDEN") != ""

// Results as cnspec returns them (shapes from real runs, values made up).
func TestSummarizeGolden(t *testing.T) {
	pkgs := make([]string, 1019)
	for i := range pkgs {
		pkgs[i] = fmt.Sprintf(`{"name":"p%d","version":"1.%d"}`, i, i)
	}
	cases := []struct {
		src  string
		res  Result
		err  error
		took time.Duration
	}{
		{src: "packages { name version }", res: Result{JSON: "[" + strings.Join(pkgs, ",") + "]"}},
		{src: "users.where(hasLoginShell) { name shell }", res: Result{JSON: `[{"name":"a","shell":"/bin/sh"},{"name":"b","shell":"/bin/zsh"},{"name":"root","shell":"/bin/sh"}]`}},
		{src: "users.where(uid == 0)", res: Result{JSON: `[{"gid":0,"name":"root","uid":0}]`}},
		{src: "packages { name }", res: Result{JSON: `[{"packages":[{"name":"a"},{"name":"b"}]}]`}},
		{src: "packages.where(name == /zzz/)", res: Result{JSON: `[]`}},
		{src: "macos.softwareupdate.updates", res: Result{JSON: `[]`}},
		{src: "ports.listening { port protocol address }", res: Result{JSON: `[{"address":"::","port":22,"protocol":"tcp6"}]`}},
		{src: "processes { pid }", res: Result{JSON: `[{"pid":1},{"pid":2}]`}},
		{src: "asset { platform version }", res: Result{JSON: `{"platform":"macos","version":"15.4"}`}},
		{src: "asset.version", res: Result{JSON: `"15.4"`}},
		{src: "users.length", res: Result{JSON: `133`}},
		{src: `file("/x").content`, res: Result{JSON: `null`}},
		{src: "os.env", res: Result{JSON: `{"A":"1","B":"2"}`, Printed: "deprecated: os.env has migrated to os.base.env\nos.env: {\n  A: \"1\"\n  B: \"2\"\n}"}},
		{src: "macos.firewall.enabled", res: Result{JSON: `true`, Printed: "[ok] value: true"}},
		{src: "users.all(uid >= 0)", res: Result{JSON: `false`, Printed: "[failed] users.all()\n  actual:   [\n    0: user {\n      name: \"nobody\"\n      gid: -2\n      uid: -2\n    }\n  ]"}},
		{src: "users.all(uid > 0)", res: Result{JSON: `false`, Printed: "[failed] users.all()\n  actual:   [\n    0: user {\n      name: \"root\"\n    }\n    1: user {\n      name: \"nobody\"\n    }\n  ]"}},
		{src: `asset.version == "1"`, res: Result{JSON: `false`, Printed: "[failed] asset.version == \"1\"\n  expected: == \"1\"\n  actual:   \"15.4\""}},
		{src: "nope.x", err: &CompileError{errors.New("failed to compile MQL: cannot find resource for identifier 'nope'")}},
		{src: "command('x').stdout", err: errors.New("permission denied")},
		{src: "packages", err: fmt.Errorf("%w (%s)", ErrTimeout, time.Minute)},
		{src: "packages { name }", res: Result{JSON: `[{"name":"a"}]`}, took: 1430 * time.Millisecond},
		{src: "packages { name }", res: Result{JSON: `[{"name":"a"},{"na`, Truncated: 9000, Printed: "packages.list: [\n  0: {\n  }\n  1: {\n  }\n… 900 more lines"}},
	}
	var b strings.Builder
	for _, c := range cases {
		fmt.Fprintf(&b, "%s\n  %s\n", c.src, Summarize(c.src, c.res, c.err, c.took))
	}
	path := filepath.Join("testdata", "summary.golden")
	if updateSummary {
		require.NoError(t, os.MkdirAll("testdata", 0o755))
		require.NoError(t, os.WriteFile(path, []byte(b.String()), 0o644))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), b.String())
}
