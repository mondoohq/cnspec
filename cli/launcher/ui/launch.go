// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/cockroachdb/errors"
	"go.mondoo.com/cnspec/cli/launcher/forms"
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
}

// argv is the command line, without the binary.
func (c command) argv() []string {
	return append(append([]string{"scan", c.conn.Name}, c.args...), c.flags...)
}

// buildCommand turns a form's values into a command. Secret values are kept
// off the command line; see writeInventory.
func buildCommand(c forms.Connector, fields []forms.Field, values []string, visible func(int) bool) (command, error) {
	out := command{conn: c, typed: map[string]*llx.Primitive{}}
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

// writeInventory asks the provider to turn the form into an asset, the way
// `cnspec scan` parses its own flags, and writes it as an inventory file
// readable only by this user. That keeps secrets out of the child's command
// line, where other users can read it.
func writeInventory(c command, dir string) (string, error) {
	p, err := providers.EnsureProvider(providers.ProviderLookup{ProviderName: c.conn.Provider}, true, nil)
	if err != nil {
		return "", errors.Wrap(err, "cannot load the "+c.conn.Provider+" provider")
	}
	rt := providers.Coordinator.NewRuntime()
	defer rt.Close()
	if err := rt.UseProvider(p.ID); err != nil {
		return "", err
	}
	res, err := rt.Provider.Instance.Plugin.ParseCLI(&plugin.ParseCLIReq{
		Connector: c.conn.Name, Args: c.args, Flags: c.typed,
	})
	if err != nil {
		return "", err
	}
	if res == nil || res.Asset == nil {
		return "", errors.New(c.conn.Name + " did not produce an asset from these settings")
	}
	inv := &inventory.Inventory{Spec: &inventory.InventorySpec{Assets: []*inventory.Asset{res.Asset}}}
	data, err := inv.ToYAML()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "inventory.yml")
	return path, os.WriteFile(path, data, 0o600)
}

// Messages of a running scan.
type (
	scanLineMsg string
	scanDoneMsg struct {
		err    error
		report string
	}
)

// scanRun is a running child process.
type scanRun struct {
	cmd     command
	argv    []string
	started time.Time
	lines   []string
	msgs    chan tea.Msg
	cancel  context.CancelFunc
	dir     string
}

const tailLines = 12

// startScan runs this binary again with the command, without a shell. The
// child writes its full report to a temporary file for the results pane.
func startScan(c command) (*scanRun, error) {
	dir, err := os.MkdirTemp("", "cnspec-ui-")
	if err != nil {
		return nil, err
	}
	argv := c.argv()
	if c.secrets {
		inv, err := writeInventory(c, dir)
		if err != nil {
			os.RemoveAll(dir)
			return nil, err
		}
		argv = []string{"scan", "--inventory-file", inv}
	}
	report := filepath.Join(dir, "report.json")
	argv = append(argv, "--output", "json-full,file="+report)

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
	if err := cmd.Start(); err != nil {
		cancel()
		os.RemoveAll(dir)
		return nil, err
	}

	r := &scanRun{cmd: c, argv: argv, started: time.Now(), msgs: make(chan tea.Msg, 64), cancel: cancel, dir: dir}
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			if line := strings.TrimSpace(ansi.Strip(sc.Text())); line != "" {
				select { // drop progress lines rather than block the child
				case r.msgs <- scanLineMsg(line):
				default:
				}
			}
		}
	}()
	go func() {
		err := cmd.Wait()
		pw.Close()
		r.msgs <- scanDoneMsg{err: err, report: report}
	}()
	return r, nil
}

// wait delivers the next message of the run to the bubbletea loop.
func (r *scanRun) wait() tea.Cmd {
	return func() tea.Msg { return <-r.msgs }
}

func (r *scanRun) add(line string) {
	r.lines = append(r.lines, line)
	if len(r.lines) > tailLines {
		r.lines = r.lines[len(r.lines)-tailLines:]
	}
}

// close stops the child if it still runs and removes its files.
func (r *scanRun) close() {
	r.cancel()
	os.RemoveAll(r.dir)
}
