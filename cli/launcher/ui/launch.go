// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/cockroachdb/errors"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/cli/progress"
	"go.mondoo.com/cnspec/cli/reporter"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
	"go.mondoo.com/mql/types"
)

// command is what a filled form runs: `cnspec scan <connector> args...`.
type command struct {
	conn  forms.Connector
	args  []string // positional arguments
	flags []string // --flag value pairs, without secrets
	env   []string
	// typed holds every flag value with its declared type, secrets included,
	// for when the command has to go through an inventory file.
	typed   map[string]*llx.Primitive
	secrets bool
	// secretValues are what the user typed into secret fields, and the
	// credentials in URIs: the MQL shell hides them in results.
	secretValues []string
	// values are the form's values by flag or label, secret fields left
	// out, to fill the form in again for a rescan.
	values map[string]string
	// mode is the cnspec command: scan when empty, or vuln, sbom, aibom
	// or discover.
	mode string
	// bundles are policy bundle URLs to scan with, instead of the
	// defaults.
	bundles []string
}

// argv is the command line, without the binary. A positional argument
// that starts with "-" goes after "--", so that it cannot read as a flag.
func (c command) argv() []string {
	if slices.ContainsFunc(c.args, func(a string) bool { return strings.HasPrefix(a, "-") }) {
		argv := append(append([]string{modeOf(c), c.conn.Name}, c.flags...), c.bundleFlags()...)
		return append(append(argv, "--"), c.args...)
	}
	argv := append(append([]string{modeOf(c), c.conn.Name}, c.args...), c.flags...)
	return append(argv, c.bundleFlags()...)
}

// targetArgv is the command line of a scan of the target, whatever runs
// on it: what tells two connections apart.
func (c command) targetArgv() []string {
	c.mode, c.bundles = "", nil
	return c.argv()
}

// bundleFlags pass the chosen policies' bundles.
func (c command) bundleFlags() []string {
	var out []string
	for _, b := range c.bundles {
		out = append(out, "--policy-bundle", b)
	}
	return out
}

// buildCommand turns a form's values into a command. Secret values, and URIs
// with a password in them, are kept off the command line; see inventoryYAML.
func buildCommand(c forms.Connector, fields []forms.Field, values []string, visible func(int) bool) (command, error) {
	out := command{conn: c, typed: map[string]*llx.Primitive{}, values: map[string]string{}}
	declared := map[string]plugin.Flag{}
	for _, fl := range c.Flags {
		declared[fl.Long] = fl
	}

	order := make([]int, 0, len(fields))
	for i := range fields {
		if visible(i) {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return fields[a].Pos - fields[b].Pos })

	for _, i := range order {
		fd, v := fields[i], strings.TrimSpace(values[i])
		if v == "" {
			if fd.Required {
				return command{}, errors.Newf("%s is required", fd.Label)
			}
			continue
		}
		if fd.Env != "" {
			out.env = append(out.env, fd.Env+"="+v)
		}
		if !fd.Secret {
			key := fd.Flag
			if key == "" {
				key = fd.Label
			}
			out.values[key] = v
			if creds := uriSecrets(v); len(creds) > 0 { // such as mongodb --host
				out.secrets = true
				out.secretValues = append(out.secretValues, creds...)
				out.values[key] = noUserinfo(v)
			}
		}
		switch {
		case fd.Special != "":
		case fd.Flag == "":
			if fd.Emit != nil {
				v = fd.Emit[v]
			}
			if v != "" {
				out.args = append(out.args, v)
			}
		case fd.Kind == forms.KindBool:
			out.typed[fd.Flag] = primitive(declared[fd.Flag], fd, v)
			if (v == "true") != (fd.Default == "true") {
				out.flags = append(out.flags, "--"+fd.Flag+"="+v)
			}
		default:
			out.typed[fd.Flag] = primitive(declared[fd.Flag], fd, v)
			if fd.Secret {
				out.secrets = true
				out.secretValues = append(out.secretValues, v)
			} else {
				out.flags = append(out.flags, "--"+fd.Flag, v)
			}
		}
	}
	return out, nil
}

func primitive(fl plugin.Flag, fd forms.Field, v string) *llx.Primitive {
	switch {
	case fd.Kind == forms.KindBool || fl.Type == plugin.FlagType_Bool:
		return llx.BoolPrimitive(v == "true")
	case fl.Type == plugin.FlagType_Int:
		n, _ := strconv.ParseInt(v, 10, 64)
		return llx.IntPrimitive(n)
	case fl.Type == plugin.FlagType_List || fd.Flag == "discover":
		return llx.ArrayPrimitiveT(splitList(v), llx.StringPrimitive, types.String)
	case fl.Type == plugin.FlagType_KeyValue:
		m := map[string]string{}
		for _, kv := range splitList(v) {
			if k, val, ok := strings.Cut(kv, "="); ok {
				m[strings.TrimSpace(k)] = val
			}
		}
		return llx.MapPrimitiveT(m, llx.StringPrimitive, types.String)
	}
	return llx.StringPrimitive(v)
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// inventoryYAML asks the provider to turn the form into an asset, the way
// `cnspec scan` parses its own flags, as an inventory. It carries the
// secrets, so it never goes on the child's command line, where other users
// can read it, and never to disk where a pipe can take it: the child reads
// it from /dev/fd/N. Only on Windows, which has no such path, it is a file
// readable only by this user, removed when the run ends.
var inventoryOf = inventoryYAML // tests replace the provider's parsing

func inventoryYAML(c command) ([]byte, error) {
	asset, err := parseAsset(c)
	if err != nil {
		return nil, err
	}
	inv := &inventory.Inventory{Spec: &inventory.InventorySpec{Assets: []*inventory.Asset{asset}}}
	return inv.ToYAML()
}

// parseAsset asks the provider to turn the form into an asset, the way
// `cnspec scan` parses its own flags.
func parseAsset(c command) (*inventory.Asset, error) {
	p, err := providers.EnsureProvider(providers.ProviderLookup{ProviderName: c.conn.Provider}, true, nil)
	if err != nil {
		return nil, errors.Wrap(err, "cannot load the "+c.conn.Provider+" provider")
	}
	rt := providers.Coordinator.NewRuntime()
	defer rt.Close()
	if err := rt.UseProvider(p.ID); err != nil {
		return nil, err
	}
	res, err := rt.Provider.Instance.Plugin.ParseCLI(&plugin.ParseCLIReq{
		Connector: c.conn.Name, Args: c.args, Flags: c.typed,
	})
	if err != nil {
		return nil, err
	}
	if res == nil || res.Asset == nil {
		return nil, errors.New(c.conn.Name + " did not produce an asset from these settings")
	}
	return res.Asset, nil
}

// Messages of a running scan; each names its run, and the UI drops those
// of a run it replaced.
type (
	scanLineMsg struct {
		run  *scanRun
		line string
	}
	scanDoneMsg struct {
		err    error
		report string
		// coll is the report, read off the UI goroutine; loadErr says why
		// there is none
		coll    *policy.ReportCollection
		loadErr error
		run     *scanRun // nil in tests: the current run
	}
)

// scanRun is a running child process.
type scanRun struct {
	id      int // its scan in the session, once done
	cmd     command
	argv    []string
	started time.Time
	lines   []string
	msgs    chan tea.Msg
	cancel  context.CancelFunc
	dir     string
	// prog is the progress stream's state, nil without one; nudge says
	// it changed.
	prog  *progressState
	nudge chan tea.Msg
	// conn is the connection the scan's target is open on.
	conn *connection
	// entry is the scan's entry in the chat (scanlog.go).
	entry string
	// out is what a run of another mode than scan prints.
	out  *runOutput
	done chan scanDoneMsg // the end, once
}

// runOutput keeps what a run prints, in memory, up to maxOutput.
type runOutput struct {
	mu  sync.Mutex
	buf strings.Builder
	cut bool
}

func (o *runOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if room := maxOutput - o.buf.Len(); room < len(p) {
		o.buf.Write(p[:max(room, 0)])
		o.cut = true
		return len(p), nil
	}
	o.buf.Write(p)
	return len(p), nil
}

// String is the output without terminal colors.
func (o *runOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	s := ansi.Strip(o.buf.String())
	if o.cut {
		s += "\n… cut at 1 MB"
	}
	return s
}

const tailLines = 12

// startScan runs this binary again with the command, without a shell. The
// child writes its full report to a temporary file for the results pane.
func startScan(c command) (*scanRun, error) {
	dir, err := os.MkdirTemp("", "cnspec-ui-")
	if err != nil {
		return nil, err
	}
	// extra are the child's files from fd 3 on: the progress stream, then
	// the inventory; Windows passes no extra files
	var extra, mine []*os.File
	var prog *progressState
	var progR *os.File
	if runtime.GOOS != "windows" {
		if sr, sw, err := os.Pipe(); err == nil {
			extra, prog, progR = append(extra, sw), &progressState{}, sr
		}
	}
	closeAll := func(fs []*os.File) {
		for _, f := range fs {
			f.Close()
		}
	}
	fail := func(err error) (*scanRun, error) {
		closeAll(extra)
		closeAll(mine)
		if progR != nil {
			progR.Close()
		}
		os.RemoveAll(dir)
		return nil, err
	}
	argv := c.argv()
	var inventory []byte
	if c.secrets {
		if inventory, err = inventoryOf(c); err != nil {
			return fail(err)
		}
		path := filepath.Join(dir, "inventory.yml")
		if runtime.GOOS == "windows" {
			if err := os.WriteFile(path, inventory, 0o600); err != nil {
				return fail(err)
			}
			inventory = nil
		} else {
			ir, iw, err := os.Pipe()
			if err != nil {
				return fail(err)
			}
			extra, mine = append(extra, ir), append(mine, iw)
			path = fmt.Sprintf("/dev/fd/%d", 3+len(extra)-1)
		}
		argv = append([]string{modeOf(c), "--inventory-file", path}, c.bundleFlags()...)
	}
	report := ""
	if modeOf(c) == "scan" {
		report = filepath.Join(dir, "report.json")
		argv = append(argv, "--output", "json-full,file="+report)
	}

	self, err := os.Executable()
	if err != nil {
		self = os.Args[0]
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, self, argv...)
	cmd.Env = append(append(os.Environ(), c.env...), "MONDOO_AUTO_UPDATE=false")
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	out := &runOutput{}
	if report == "" {
		cmd.Stdout = out // what the command prints is its result; the log stays the progress
	}
	r := &scanRun{out: out, cmd: c, argv: argv, started: time.Now(), msgs: make(chan tea.Msg, 64), cancel: cancel, dir: dir, nudge: make(chan tea.Msg, 1), done: make(chan scanDoneMsg, 1)}
	cmd.ExtraFiles = extra
	if prog != nil {
		cmd.Env = append(cmd.Env, progress.StreamEnvVar+"=fd:3")
		r.prog = prog
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return fail(err)
	}
	closeAll(extra) // the child has its own copies; readers end when it exits
	if prog != nil {
		go prog.read(progR, r.nudge)
	}
	if len(mine) > 0 {
		iw := mine[0]
		go func() {
			_, _ = iw.Write(inventory)
			iw.Close()
		}()
	}

	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			if line := strings.TrimSpace(ansi.Strip(sc.Text())); line != "" {
				select { // drop progress lines rather than block the child
				case r.msgs <- scanLineMsg{r, line}:
				default:
				}
			}
		}
	}()
	go func() {
		err := cmd.Wait()
		pw.Close()
		done := scanDoneMsg{err: err, report: report, run: r}
		if report != "" {
			done.coll, done.loadErr = reporter.LoadCollectionFile(report)
		}
		r.done <- done // never blocks: room for one
	}()
	return r, nil
}

// wait delivers the next message of the run to the bubbletea loop.
func (r *scanRun) wait() tea.Cmd {
	return func() tea.Msg {
		select { // the log's last lines before the end
		case msg := <-r.msgs:
			return msg
		default:
		}
		select {
		case msg := <-r.msgs:
			return msg
		case <-r.nudge:
			return scanProgressMsg{r}
		case msg := <-r.done:
			return msg
		}
	}
}

func (r *scanRun) add(line string) {
	r.lines = append(r.lines, line)
	if len(r.lines) > tailLines {
		r.lines = r.lines[len(r.lines)-tailLines:]
	}
}

// removeFiles removes the run's files: its inventory and report.
func (r *scanRun) removeFiles() { os.RemoveAll(r.dir) }

// close stops the child if it still runs and removes its files.
func (r *scanRun) close() {
	r.cancel()
	os.RemoveAll(r.dir)
}
