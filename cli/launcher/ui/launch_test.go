// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/internal/reportfixture"
)

// childEnv makes the test binary act as the scan child: it prints the
// inventory it was given and exits.
const childEnv = "CNSPEC_UI_TEST_CHILD"

func TestMain(m *testing.M) {
	if os.Getenv(childEnv) == "1" {
		args := os.Args[1:]
		i := slices.Index(args, "--inventory-file")
		if i < 0 || i+1 >= len(args) {
			fmt.Println("no inventory")
			os.Exit(1)
		}
		b, err := os.ReadFile(args[i+1])
		if err != nil {
			fmt.Println("read:", err)
			os.Exit(1)
		}
		fmt.Printf("path=%s\n%s", args[i+1], b)
		os.Exit(0)
	}
	os.Exit(hermetic(m))
}

// hermetic runs the tests apart from the machine: no agent or model
// server of its own, no variables that point at one, and a short TMPDIR,
// so the agent bridge's socket path fits on every OS (macOS's default
// TMPDIR is too long for it under a test's temporary directories).
func hermetic(m *testing.M) int {
	findAgents = func() ([]agent.Found, []string) { return nil, nil }
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if agent.IsAgentEnv(k) {
			os.Unsetenv(k)
		}
	}
	if runtime.GOOS != "windows" {
		dir, err := os.MkdirTemp("/tmp", "cnspec-ui-test-")
		if err != nil {
			fmt.Println(err)
			return 1
		}
		defer os.RemoveAll(dir)
		os.Setenv("TMPDIR", dir)
	}
	return m.Run()
}

// A scan with secrets gets its inventory through a pipe: the secrets are
// never on the command line, nor in a file.
func TestInventoryThroughPipe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows passes a 0600 file")
	}
	const secret = "hunter2secret"
	prev := inventoryOf
	inventoryOf = func(command) ([]byte, error) { return []byte("password: " + secret + "\n"), nil }
	t.Cleanup(func() { inventoryOf = prev })

	c := command{conn: connector(t, "ssh"), args: []string{"root@box"}, secrets: true, mode: "vuln",
		env: []string{childEnv + "=1"}}
	r, err := startScan(c)
	require.NoError(t, err)
	defer r.removeFiles()
	for _, a := range r.argv {
		assert.NotContains(t, a, secret, "not on the command line")
	}
	done := <-r.done
	require.NoError(t, done.err, r.out.String())
	out := r.out.String()
	assert.Regexp(t, `^path=/dev/fd/\d+\n`, out)
	assert.Contains(t, out, "password: "+secret, "the child read it")
	ents, _ := os.ReadDir(r.dir)
	assert.Empty(t, ents, "no file holds it")
}

// A positional value that starts with "-" goes after "--": it cannot read
// as a flag.
func TestArgvDashes(t *testing.T) {
	c := command{conn: connector(t, "ssh"), args: []string{"-oProxyCommand=x"}, flags: []string{"--password-file", "p"}}
	assert.Equal(t, []string{"scan", "ssh", "--password-file", "p", "--", "-oProxyCommand=x"}, c.argv())
	c.args = []string{"root@box"}
	assert.Equal(t, []string{"scan", "ssh", "root@box", "--password-file", "p"}, c.argv(), "no -- when it does not need one")
}

// A URI with a password in a field that is not secret, as the form of
// mongo allows, goes through the inventory too, and results hide it.
func TestURIPasswordOffTheCommandLine(t *testing.T) {
	f := newForm(connector(t, "mongo"), nil)
	uri := (&url.URL{Scheme: "mongodb", User: url.UserPassword("admin", "hunter@2"), Host: "db.example:27017", Path: "/x"}).String()
	set(t, f, "host", uri)
	c := build(t, f)
	assert.True(t, c.secrets)
	assert.Equal(t, []string{"hunter%402", "hunter@2"}, c.secretValues)
	assert.Equal(t, "mongodb://db.example:27017/x", c.values["host"], "a rescan's form has no password")
	assert.Equal(t, uri, string(c.typed["host"].Value), "the scan does")

	f = newForm(connector(t, "mongo"), nil)
	set(t, f, "host", "mongodb://db.example")
	c = build(t, f)
	assert.False(t, c.secrets)
	assert.Empty(t, c.secretValues)

	if runtime.GOOS == "windows" {
		return // it runs the child, as TestInventoryThroughPipe
	}
	prev := inventoryOf
	inventoryOf = func(command) ([]byte, error) { return []byte("x\n"), nil }
	t.Cleanup(func() { inventoryOf = prev })
	set(t, f, "host", "mongodb://admin:hunter2@db.example")
	c = build(t, f)
	c.mode, c.env = "vuln", []string{childEnv + "=1"}
	r, err := startScan(c)
	require.NoError(t, err)
	defer r.removeFiles()
	<-r.done
	assert.NotContains(t, strings.Join(r.argv, " "), "hunter2")
}

// An error text can hold many URIs in one word: the time it takes grows with
// its length only.
func TestNoUserinfoLongChain(t *testing.T) {
	chain := strings.Repeat("a://h/", 50_000)
	start := time.Now()
	assert.Equal(t, chain+"a://h", noUserinfo(chain+"a://u:pw@h"))
	assert.Less(t, time.Since(start), 5*time.Second)
}

// A Terraform form reads source code unless the user picks a plan or a state.
func TestTerraformKinds(t *testing.T) {
	for _, name := range []string{"terraform", "opentofu"} {
		f := newForm(connector(t, name), func(string) []string { return nil })
		kind := slices.IndexFunc(f.fields, func(fd forms.Field) bool { return fd.Label == "kind" })
		path := slices.IndexFunc(f.fields, func(fd forms.Field) bool { return fd.Label == "path" })
		f.values[path] = "infra"
		for _, tc := range []struct {
			pick string
			want []string
		}{
			{"", []string{"infra"}}, // the form as it opens
			{"code", []string{"infra"}},
			{"plan", []string{"plan", "infra"}},
			{"state", []string{"state", "infra"}},
		} {
			if tc.pick != "" {
				f.values[kind] = tc.pick
			}
			c, err := buildCommand(f.conn, f.fields, f.values, f.visible)
			require.NoError(t, err)
			assert.Equal(t, tc.want, c.args, "%s %q", name, tc.pick)
		}
	}
}

// User info in URIs (a password, a token) never reaches the agent or a
// notice.
func TestNoUserinfo(t *testing.T) {
	assert.Equal(t, "https://registry.example/v2 and postgres://db:5432/x",
		noUserinfo("https://user:s3cret@registry.example/v2 and postgres://admin:pw@db:5432/x"))
	assert.Equal(t, "admin@box", noUserinfo("admin@box"), "an ssh target is not a URI")
	for in, want := range map[string]string{
		"mongodb://user:aa@bb@host/db":               "mongodb://host/db", // typed as it is, not percent-encoded
		"mongodb://user:a/b@host":                    "mongodb://host",
		"mongodb://user:a@b/c?d#e@host x@y":          "mongodb://host x@y",
		"https://token@host":                         "https://host",
		"https://host/image@v1":                      "https://host/image@v1",
		"https://host/a,https://u:pw@other/b":        "https://host/a,https://other/b",
		`Get "https://user:pw@host/index.yaml": 401`: `Get "https://host/index.yaml": 401`,
	} {
		assert.Equal(t, want, noUserinfo(in), in)
	}
}

// The form warns about a field whose value runs as a command.
func TestRunsCommandWarning(t *testing.T) {
	m := newModel(nil, Options{})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.Update(openFormMsg{conn: connector(t, "mcp")})
	require.Equal(t, screenForm, m.screen)
	assert.NotContains(t, ansi.Strip(m.View()), "runs as a command")
	for i, fd := range m.form.fields {
		if fd.Flag == "" && fd.Pos == 1 {
			m.form.values[i] = "my-mcp-server --stdio"
		}
	}
	assert.Contains(t, ansi.Strip(m.View()), "runs as a command on this computer: check it")
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 12}) // no room for the help
	assert.Contains(t, ansi.Strip(m.View()), "runs as a command on this computer: check it")
}

// An export never writes through a link or over a file that is there.
func TestExportNoFollow(t *testing.T) {
	t.Chdir(t.TempDir())
	target := filepath.Join(t.TempDir(), "victim")
	name := "cnspec-report-" + now().Format("20060102-150405") + ".json"
	require.NoError(t, os.Symlink(target, name))
	_, err := exportReport(reportfixture.Sample(), "json")
	require.Error(t, err)
	_, err = os.Stat(target)
	assert.True(t, os.IsNotExist(err), "nothing written through the link")
	testClock = testClock.Add(time.Second)
	name, err = exportReport(reportfixture.Sample(), "json")
	require.NoError(t, err)
	fi, err := os.Lstat(name)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
}

// What a command prints is kept up to 1 MB.
func TestRunOutputCap(t *testing.T) {
	o := &runOutput{}
	chunk := []byte(strings.Repeat("x", 64<<10))
	for range 40 {
		n, err := o.Write(chunk)
		require.NoError(t, err)
		require.Equal(t, len(chunk), n, "the child never blocks")
	}
	s := o.String()
	assert.LessOrEqual(t, len(s), maxOutput+64)
	assert.True(t, strings.HasSuffix(s, "… cut at 1 MB"))
}
