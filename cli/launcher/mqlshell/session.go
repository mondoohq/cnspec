// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package mqlshell

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spf13/viper"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/cli/printer"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/mqlc/parser"
	"go.mondoo.com/mql/mqlx"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
)

// Limits of a query.
const (
	DefaultTimeout  = 30 * time.Second
	DefaultMaxBytes = 16 << 10
	// MaxStuck is how many timed-out queries may still run in the
	// background before a session takes no more.
	MaxStuck = 4
)

// ErrStuck is a query refused while too many timed-out ones still run.
var ErrStuck = errors.New("earlier queries are still running after their timeout; wait for them, or disconnect and connect again")

// Session is a live connection to one target that runs MQL. The
// connection's credentials came from the scan form; they stay in it.
type Session struct {
	// Name is the asset queries run on, for the user to see.
	Name     string
	Timeout  time.Duration
	MaxBytes int

	// assets are the connected asset and those it discovered; queries run
	// on assets[current]. pick connects to another one.
	assets  []Asset
	current int
	pick    func(ctx context.Context, i int) error

	secrets []string // values never to return
	// stuck counts queries still running after their timeout: the
	// executor cannot be stopped, so at most MaxStuck are left behind.
	stuck   atomic.Int32
	compile func(src string) (compiled, error)
	schema  func() resources.ResourcesSchema
	// complete completes partial MQL on the asset queries run on
	complete func(text string) []Suggestion
	close    func()
}

// Complete completes partial MQL with the connected asset's providers, as
// `cnspec shell` does; it is safe to call from another goroutine than the
// one running queries.
func (s *Session) Complete(text string) []Suggestion {
	if s == nil || s.complete == nil {
		return nil
	}
	return s.complete(text)
}

// Asset is an asset a session can query.
type Asset struct {
	Name, Platform string
}

// Assets are the connected asset and those its connection discovered.
func (s *Session) Assets() []Asset { return s.assets }

// Schema is the schema the session compiles against: its providers'.
func (s *Session) Schema() resources.ResourcesSchema { return s.schema() }

// Current is the index of the asset queries run on.
func (s *Session) Current() int { return s.current }

// Pick makes queries run on the i-th asset, connecting to it if needed.
func (s *Session) Pick(ctx context.Context, i int) error {
	if i < 0 || i >= len(s.assets) {
		return fmt.Errorf("no asset %d", i)
	}
	if i == s.current {
		return nil
	}
	if s.pick != nil {
		if err := s.pick(ctx, i); err != nil {
			return errors.New(s.scrub(err.Error()))
		}
	}
	s.current, s.Name = i, s.assets[i].Name
	return nil
}

// compiled is a query ready to run.
type compiled struct {
	bundle *llx.CodeBundle
	// asset is the index of the asset run queries
	asset int
	run   func(ctx context.Context) (any, error)
	// printed is the result as cnspec shell prints it, once run returned;
	// nil where there is no printer (tests)
	printed func() string
	// verdict is the result read as a check, once run returned
	verdict func() Verdict
}

// Connect connects to the asset and keeps the connection open. secrets
// are the values the user typed into secret fields: no result shows them.
func Connect(ctx context.Context, asset *inventory.Asset, secrets []string) (*Session, error) {
	env, err := mqlx.NewEnv()
	if err != nil {
		return nil, err
	}
	conn, err := env.Connect(ctx, asset)
	if err != nil {
		_ = env.Close()
		return nil, err
	}
	root := conn.Asset()
	s := &Session{Name: assetName(root, asset), secrets: secrets,
		schema: func() resources.ResourcesSchema { return providers.Coordinator.Schema() },
	}
	// the assets: the connected one, then those it discovered
	found := []*inventory.Asset{root}
	s.assets = []Asset{{Name: s.Name, Platform: platformTitle(root)}}
	for _, a := range discovered(conn) {
		found = append(found, a)
		s.assets = append(s.assets, Asset{Name: assetName(a, nil), Platform: platformTitle(a)})
	}
	conns := map[int]*mqlx.Conn{0: conn}
	cur, curAsset := conn, 0
	var curMu sync.Mutex // complete reads cur from another goroutine
	s.pick = func(ctx context.Context, i int) error {
		c, ok := conns[i]
		if !ok {
			var err error
			if c, err = env.Connect(ctx, found[i]); err != nil {
				return err
			}
			conns[i] = c
		}
		curMu.Lock()
		cur, curAsset = c, i
		curMu.Unlock()
		return nil
	}
	s.close = func() {
		for _, c := range conns {
			c.Close()
		}
		_ = env.Close()
	}
	s.complete = func(text string) []Suggestion {
		curMu.Lock()
		c := cur
		curMu.Unlock()
		return CompleteWith(mqlc.NewConfigFrom(c.Runtime(), mql.DefaultFeatures), text)
	}
	s.compile = func(src string) (compiled, error) {
		q, err := env.Compile(src)
		if err != nil {
			return compiled{}, err
		}
		curMu.Lock()
		conn, on := cur, curAsset
		curMu.Unlock()
		var last *mqlx.Result
		c := compiled{bundle: q.Bundle(), asset: on}
		c.run = func(ctx context.Context) (any, error) {
			res, err := q.EvalOn(ctx, conn)
			if err != nil {
				return nil, err
			}
			last = res
			if ferr := res.Err(); ferr != nil && res.Value() == nil {
				return nil, ferr
			}
			return res.Value(), nil
		}
		c.printed = func() string {
			if last == nil {
				return ""
			}
			raw, bundle := last.Raw()
			return Printed(bundle, raw, conn.Runtime().Schema())
		}
		c.verdict = func() Verdict {
			if last == nil {
				return Errored
			}
			raw, bundle := last.Raw()
			return verdictOf(bundle, raw)
		}
		return c, nil
	}
	return s, nil
}

// discovered are the assets a connection found, as with --discover.
func discovered(conn *mqlx.Conn) []*inventory.Asset {
	rt, ok := conn.Runtime().(*providers.Runtime)
	if !ok || rt.Provider == nil || rt.Provider.Connection == nil {
		return nil
	}
	inv := rt.Provider.Connection.Inventory
	if inv == nil || inv.Spec == nil {
		return nil
	}
	return inv.Spec.Assets
}

func platformTitle(a *inventory.Asset) string {
	if a == nil || a.Platform == nil {
		return ""
	}
	if a.Platform.Title != "" {
		return a.Platform.Title
	}
	return a.Platform.Name
}

func assetName(connected, asked *inventory.Asset) string {
	for _, a := range []*inventory.Asset{connected, asked} {
		switch {
		case a == nil:
		case a.Name != "":
			return a.Name
		case len(a.Connections) > 0 && a.Connections[0].Host != "":
			return a.Connections[0].Host
		case len(a.Connections) > 0:
			return a.Connections[0].Type
		}
	}
	return "the target"
}

// Close ends the connection.
func (s *Session) Close() {
	if s != nil && s.close != nil {
		s.close()
		s.close = nil
	}
}

// Result is a query's result as compact JSON, and as cnspec shell prints
// it.
type Result struct {
	JSON      string
	Truncated int  // bytes left out
	AtLeast   bool // Truncated is a lower bound: the encoding stopped early
	// Printed is the result as cnspec shell prints it, without colors:
	// assertions with what was expected and found, nesting, deprecation
	// notices. At most MaxPrintedLines lines, secrets scrubbed; empty where
	// there is no printer.
	Printed string
	// Verdict is the result read as a policy check.
	Verdict Verdict
}

// MaxPrintedLines caps Printed, as the shell caps its output.
const MaxPrintedLines = 1024

// Printed is a result as cnspec shell prints it, plain: deprecation
// notices, then the printer's text.
func Printed(bundle *llx.CodeBundle, raw map[string]*llx.RawResult, schema resources.ResourcesSchema) string {
	var b strings.Builder
	for _, n := range mqlc.DeprecationNotices(bundle, schema) {
		b.WriteString("deprecated: " + n + "\n")
	}
	b.WriteString(printer.PlainNoColorPrinter.Results(bundle, raw))
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	if len(lines) > MaxPrintedLines {
		lines = append(lines[:MaxPrintedLines], fmt.Sprintf("… %d more lines", len(lines)-MaxPrintedLines))
	}
	return strings.Join(lines, "\n")
}

// Incomplete tells whether src is MQL that goes on, as a block left open,
// and the indent its next line takes: cnspec shell continues on a new line
// then.
func Incomplete(src string) (indent int, ok bool) {
	_, err := parser.Parse(src)
	var inc *parser.ErrIncomplete
	if errors.As(err, &inc) {
		return inc.Indent, true
	}
	return 0, false
}

// ErrTimeout is a query that did not finish in time.
var ErrTimeout = errors.New("the query did not finish in time")

// Run compiles the query, checks it against the rules and runs it, within
// the session's time and size limits.
func (s *Session) Run(ctx context.Context, src string, rules ...Rule) (Result, error) {
	return s.RunCapped(ctx, src, s.maxBytes(), rules...)
}

// RunCapped is Run with its own cap on the result's bytes: the user's own
// queries keep more of a result than the agent reads.
func (s *Session) RunCapped(ctx context.Context, src string, maxBytes int, rules ...Rule) (Result, error) {
	return s.run(ctx, anyAsset, src, maxBytes, rules...)
}

// ErrOtherAsset is a query that was for another asset than the one queries
// run on now.
var ErrOtherAsset = errors.New("queries run on another asset now, so this one did not run; send it again")

// anyAsset lets a query run on whichever asset is current.
const anyAsset = -1

// RunOn is RunCapped for a query that may only run on the asset with this
// index: with another one picked, it does not run.
func (s *Session) RunOn(ctx context.Context, asset int, src string, maxBytes int, rules ...Rule) (Result, error) {
	return s.run(ctx, asset, src, maxBytes, rules...)
}

func (s *Session) run(ctx context.Context, asset int, src string, maxBytes int, rules ...Rule) (Result, error) {
	if s.stuck.Load() >= MaxStuck {
		return Result{}, ErrStuck
	}
	c, err := s.compile(src)
	if err != nil {
		return Result{}, &CompileError{err}
	}
	if asset != anyAsset && c.asset != asset {
		return Result{}, ErrOtherAsset
	}
	if err := Check(c.bundle, s.schema(), rules...); err != nil {
		return Result{}, err
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	type out struct {
		v   any
		err error
	}
	done := make(chan out, 1)
	var mu sync.Mutex
	finished, left := false, false
	go func() { // the executor does not stop on its own: leave it behind
		v, err := c.run(ctx)
		mu.Lock()
		finished = true
		if left {
			s.stuck.Add(-1)
		}
		mu.Unlock()
		done <- out{v, err}
	}()
	select {
	case <-ctx.Done():
		mu.Lock()
		if !finished {
			left = true
			s.stuck.Add(1)
		}
		mu.Unlock()
		return Result{}, fmt.Errorf("%w (%s)", ErrTimeout, timeout)
	case o := <-done:
		if o.err != nil {
			return Result{}, WithText(o.err, s.scrub(o.err.Error()))
		}
		// encoded a little past the limit: a secret across the cut is
		// still scrubbed
		data, more, err := encodeCapped(o.v, maxBytes+scrubSlack)
		if err != nil {
			data = []byte(fmt.Sprintf("%q", fmt.Sprint(o.v)))
		}
		res := limit(s.scrub(string(data)), maxBytes)
		res.AtLeast = more
		if c.printed != nil {
			res.Printed = s.scrub(c.printed())
		}
		res.Verdict = c.verdict()
		return res, nil
	}
}

// scrub hides the secrets the session was connected with.
func (s *Session) scrub(text string) string { return Hide(text, s.secrets) }

// Hide replaces the secrets in text, also where they are written as JSON, as
// a quoted string or in base64. Secrets under three characters stay: they
// would match everywhere.
func Hide(text string, secrets []string) string {
	var forms []string
	for _, sec := range secrets {
		if len(sec) < 3 {
			continue
		}
		forms = append(forms, sec, quotedForm(strconv.Quote(sec)))
		var b strings.Builder
		enc := json.NewEncoder(&b)
		for _, html := range []bool{true, false} { // & as \u0026, or as it is
			b.Reset()
			enc.SetEscapeHTML(html)
			if enc.Encode(sec) == nil {
				forms = append(forms, quotedForm(strings.TrimSpace(b.String())))
			}
		}
		if len(sec) >= 6 {
			forms = append(forms, base64.StdEncoding.EncodeToString([]byte(sec)))
		}
	}
	// the longest first: a secret can be a part of another
	slices.SortFunc(forms, func(a, b string) int { return cmp.Or(len(b)-len(a), strings.Compare(a, b)) })
	for _, f := range slices.Compact(forms) {
		text = strings.ReplaceAll(text, f, "••••••")
	}
	return text
}

// quotedForm is a quoted string without its quotes.
func quotedForm(s string) string { return s[1 : len(s)-1] }

// scrubSlack is how far past the limit a result is encoded.
const scrubSlack = 4 << 10

func (s *Session) maxBytes() int {
	if s.MaxBytes <= 0 {
		return DefaultMaxBytes
	}
	return s.MaxBytes
}

func limit(data string, max int) Result {
	if len(data) <= max {
		return Result{JSON: data}
	}
	cut := max
	for cut > 0 && (data[cut]&0xC0) == 0x80 { // not inside a character
		cut--
	}
	return Result{JSON: data[:cut], Truncated: len(data) - cut}
}

// UserRule is the permissions block of the user's mondoo.yml, or of the
// MONDOO_PERMISSIONS_DENY environment variable.
func UserRule() Rule {
	var p ResourcePermissions
	_ = viper.UnmarshalKey("permissions", &p)
	if len(p.Deny) == 1 && strings.Contains(p.Deny[0], ",") {
		p.Deny = strings.Split(p.Deny[0], ",")
	}
	// Read by name: UnmarshalKey does not look up the variables of nested keys.
	// Like every variable, it takes the place of the config file's setting.
	env := os.Getenv("MONDOO_PERMISSIONS_DENY")
	if env != "" {
		p.Deny = nil
		for _, name := range strings.Split(env, ",") {
			if name = strings.TrimSpace(name); name != "" {
				p.Deny = append(p.Deny, name)
			}
		}
	}
	source := ""
	switch {
	case env != "":
		source = "in MONDOO_PERMISSIONS_DENY"
	case viper.ConfigFileUsed() != "":
		source = "in " + viper.ConfigFileUsed()
	}
	return Rule{Permissions: p, Source: source}
}

// Needs is what src needs the user's approval for in mode, when the agent
// wrote it; it compiles the query without running it.
func (s *Session) Needs(src string, mode Mode) (Needed, error) {
	c, err := s.compile(src)
	if err != nil {
		return Needed{}, &CompileError{err}
	}
	n := Needed{Commands: Uses(c.bundle, s.schema(), Approval)}
	if mode != ModeAuto {
		n.Network = Uses(c.bundle, s.schema(), Network)
	}
	return n, nil
}

// WithTestAssets gives a test session discovered assets: picking one
// renames the session, as a real one does.
func (s *Session) WithTestAssets(assets ...Asset) *Session {
	s.assets = append(s.assets[:1], assets...)
	return s
}

// NewTestSession is a session that compiles with schema and runs queries
// with exec, for tests.
func NewTestSession(name string, schema resources.ResourcesSchema, compile func(string) (*llx.CodeBundle, error),
	exec func(context.Context, *llx.CodeBundle) (any, error), secrets ...string,
) *Session {
	s := &Session{Name: name, secrets: secrets, assets: []Asset{{Name: name}}, schema: func() resources.ResourcesSchema { return schema },
		complete: func(text string) []Suggestion {
			return CompleteWith(mqlc.NewConfig(schema, mql.DefaultFeatures), text)
		},
	}
	s.compile = func(src string) (compiled, error) {
		b, err := compile(src)
		if err != nil {
			return compiled{}, err
		}
		v := Skip
		run := func(ctx context.Context) (any, error) {
			res, err := exec(ctx, b)
			if ok, is := res.(bool); is && ok {
				v = Pass
			} else if is {
				v = Fail
			}
			return res, err
		}
		return compiled{bundle: b, asset: s.current, run: run, verdict: func() Verdict { return v }}, nil
	}
	return s
}
