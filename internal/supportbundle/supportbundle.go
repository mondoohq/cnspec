// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package supportbundle gathers the artifacts a cnspec scan produces into a
// single directory that users can hand to Mondoo support for analysis.
// Activated via --collect-support-bundle on `cnspec scan`.
//
// On Finalize the directory is packed into a sibling <bundle>.tar.gz and the
// directory itself is removed, leaving a single archive to share.
//
// Layout produced (inside the tarball, under a single <bundle>/ root):
//
//	<bundle>/
//	  manifest.json           # cnspec/cnquery versions, OS/arch, scan args, host
//	  providers.json          # installed providers + versions
//	  debug.log               # cnspec's log with microsecond timestamps, and
//	                          #   every provider process's, each line prefixed
//	                          #   [provider <name> <version> pid=<pid>]
//	  resources.jsonl         # one CPU/memory sample per second (see resources.go)
//	  resources-summary.json  # the run's CPU and memory, attributed, with findings
//	  providers-diagnostics.json # per provider process: native calls, fallbacks,
//	                          #   commands run, and profiles written
//	  profiles/               # extended bundles only: CPU and heap profiles of
//	                          #   cnspec and every provider process
//	  debug/                  # the scandump.Run directory
//	    mondoo-debug-inventory-unresolved.json   # cnquery side (via logger.DumpLocal)
//	    report.json                              # run-level cnspec
//	    assets-resolved.json
//	    resolved_mql_bundle.mql.yaml
//	    server-features.json                     # features the server turned on
//	    <asset>/                                  # one directory per scanned asset
//	      scan-stats.json                         # the metrics uploaded for this asset
//	      assetBundle.yaml
//	      policyFilters.yaml
//	      assetFilters.yaml
//	      resolvedPolicy.json
//	      resolved-policy.dot
//	      filter-queries.dot
package supportbundle

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/cockroachdb/errors"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec"
	"go.mondoo.com/cnspec/internal/privatedir"
	"go.mondoo.com/cnspec/internal/reportfile"
	"go.mondoo.com/cnspec/internal/scandump"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/logger"
	"go.mondoo.com/mql/providers"
)

// debugSubdir is the directory under the bundle root that holds per-run /
// per-asset debug artifacts. It's the path cnquery-side dumps are pointed at
// via logger.DumpLocal, and is where scandump.Run is rooted.
const debugSubdir = "debug"

// Bundle owns a support-bundle output directory. Activate stands up the dump
// pipeline and global-state mutations; Finalize writes the metadata files
// and restores everything Activate touched.
type Bundle struct {
	// Dir is the absolute bundle root. After Finalize it is removed in favor
	// of the tarball (see Archive).
	Dir string
	// Archive is the absolute path to the <bundle>.tar.gz produced by Finalize.
	// Empty until Finalize succeeds in packing the directory.
	Archive string
	// Args are the command-line arguments recorded in the manifest. Pass them
	// through RedactArgs first.
	Args []string
	// Features are the features the scan was configured with, recorded in
	// the manifest.
	Features []string
	// Extended adds the collection that costs the scan something: CPU and
	// heap profiles of cnspec and every provider process, and a memory
	// reading after every query. Set before Activate.
	Extended bool

	started        time.Time
	debugDir       string
	logFile        *debugLog
	prevDump       string
	prevLogger     zerolog.Logger
	prevLevel      zerolog.Level
	run            *scandump.Run
	finalizeMu     sync.Mutex
	finalized      bool
	announced      bool
	fatalFinalizes bool

	res *resourceCollection
	// resourceLine is printed with the bundle path; empty when no summary
	// was written.
	resourceLine string
}

// New creates a bundle directory at the given path. If path is empty, a
// timestamped directory under the current working directory is used. Only the
// current user can access the directory.
func New(path string) (*Bundle, error) {
	started := time.Now().UTC()

	name := "cnspec-support-bundle-" + started.Format("20060102T150405Z")
	if path == "" {
		path = name
	}

	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, errors.Wrap(err, "failed to resolve support-bundle path")
	}
	if exists, reusable := existingDir(abs); exists && !reusable {
		abs = filepath.Join(abs, name)
	}
	if err := privatedir.Ensure(abs); err != nil {
		return nil, errors.Wrap(err, "failed to create support-bundle directory")
	}

	return &Bundle{
		Dir:      abs,
		started:  started,
		debugDir: filepath.Join(abs, debugSubdir),
	}, nil
}

// existingDir reports whether path is a directory, and whether the bundle can take
// it over: only an empty one that nobody else can access. Finalize removes the
// bundle's directory with everything in it, and the bundle must not change who can
// access a directory that others use, such as /tmp. In any other directory the
// bundle gets a new one of its own.
func existingDir(path string) (exists, reusable bool) {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return false, false
	}
	if privatedir.Check(path) != nil || !privatedir.Private(info) {
		return true, false
	}
	entries, err := os.ReadDir(path)
	return true, err == nil && len(entries) == 0
}

// Activate stands up the dump pipeline:
//
//   - forces zerolog to debug level so dump helpers fire,
//   - creates a scandump.Run under <bundle>/debug and attaches it to ctx,
//   - points cnquery's logger.DumpLocal at the same dir so its
//     inventory-unresolved dump lands in the bundle,
//   - tees zerolog output to <bundle>/debug.log with microsecond timestamps,
//   - copies what provider processes print (their logs, at debug level while
//     the bundle collects) into debug.log, each line marked with its provider;
//     the terminal still gets only the provider lines it got before.
//
// Returns the augmented context. Must be paired with Finalize.
func (b *Bundle) Activate(parent context.Context) (context.Context, error) {
	// Force debug level so dump helpers and cnquery's gated DebugDumpJSON
	// actually fire.
	b.prevLevel = zerolog.GlobalLevel()
	if b.prevLevel > zerolog.DebugLevel {
		zerolog.SetGlobalLevel(zerolog.DebugLevel)
	}

	run, err := scandump.NewRun(b.debugDir)
	if err != nil {
		return parent, errors.Wrap(err, "failed to create scandump run")
	}
	b.run = run

	// Point cnquery's mql/logger.DebugDumpJSON at the same directory. It
	// writes "<DumpLocal><name>.json", so the trailing prefix is intentional.
	b.prevDump = logger.DumpLocal
	logger.DumpLocal = filepath.Join(run.Dir, "mondoo-debug-")

	// Tee logs to debug.log with full timestamps; the CLI console writer
	// strips them.
	logPath := filepath.Join(b.Dir, "debug.log")
	f, err := reportfile.Create(logPath)
	if err != nil {
		return parent, errors.Wrap(err, "failed to create support-bundle debug log")
	}
	b.logFile = newDebugLog(f, b.prevLevel)
	_, _ = b.logFile.Write([]byte(debugLogHeader))

	consoleSink := zerolog.ConsoleWriter{
		Out:        logger.LogOutputWriter,
		NoColor:    false,
		TimeFormat: time.Kitchen,
	}
	fileSink := fatalFlushWriter{
		w: zerolog.ConsoleWriter{
			Out:     b.logFile,
			NoColor: true,
			// The event's own timestamp is serialized at zerolog's
			// TimeFieldFormat, whole seconds. Stamping the line when it is
			// written gives cnspec's lines the same precision as the
			// provider lines interleaved with them, which are stamped when
			// cnspec reads them.
			FormatTimestamp: func(any) string { return b.logFile.now().Format(debugLogTime) },
		},
		onFatal: b.finalizeOnFatal,
	}
	b.prevLogger = log.Logger
	log.Logger = zerolog.New(zerolog.MultiLevelWriter(consoleSink, fileSink)).
		Level(zerolog.GlobalLevel()).
		With().Timestamp().Logger()

	// Provider output is copied before collection starts, so the providers'
	// own lines about starting diagnostics are in debug.log too.
	providers.SetProviderOutput(b.logFile.providerLine)
	b.res = startResourceCollection(b.Dir, b.Extended)

	log.Debug().Str("dir", b.Dir).Bool("extended", b.Extended).Msg("support bundle collection started")
	return scandump.WithRun(parent, run), nil
}

// HookFatal makes a Fatal log event finalize the bundle before the process
// exits. zerolog exits right after writing a Fatal event, so this is the only
// chance to flush on log.Fatal paths.
//
// The bundle is finalized by its own debug.log writer once the Fatal event is
// written there, not by a zerolog hook: hooks run before the event is
// written, so finalizing from one would close debug.log first and drop the
// one line that says why the scan stopped.
func (b *Bundle) HookFatal() {
	b.finalizeMu.Lock()
	b.fatalFinalizes = true
	b.finalizeMu.Unlock()
}

func (b *Bundle) finalizeOnFatal() {
	b.finalizeMu.Lock()
	on := b.fatalFinalizes
	b.finalizeMu.Unlock()
	if on {
		b.FinalizeAndAnnounce(os.Stderr)
	}
}

// fatalFlushWriter writes the bundle's debug.log and calls onFatal after it
// has written a Fatal event.
type fatalFlushWriter struct {
	w       io.Writer
	onFatal func()
}

func (f fatalFlushWriter) Write(p []byte) (int, error) { return f.w.Write(p) }

func (f fatalFlushWriter) WriteLevel(level zerolog.Level, p []byte) (int, error) {
	n, err := f.w.Write(p)
	if level == zerolog.FatalLevel && f.onFatal != nil {
		f.onFatal()
	}
	return n, err
}

// FinalizeAndAnnounce wraps Finalize with a user-visible note on the bundle
// path. Safe to call multiple times; only announces once.
func (b *Bundle) FinalizeAndAnnounce(w io.Writer) {
	if b == nil {
		return
	}
	if err := b.Finalize(); err != nil {
		log.Warn().Err(err).Msg("support bundle finalize had errors")
	}
	if !b.announced {
		fmt.Fprintf(w, "support bundle written to: %s\n", b.outputPath())
		if b.resourceLine != "" {
			fmt.Fprintln(w, b.resourceLine)
		}
		b.announced = true
	}
}

// outputPath is the user-facing artifact path: the tarball once Finalize has
// packed it, otherwise the bundle directory (e.g. when archiving failed and we
// kept the directory).
func (b *Bundle) outputPath() string {
	if b.Archive != "" {
		return b.Archive
	}
	return b.Dir
}

// Finalize writes manifest.json + providers.json, restores global logger
// state, and closes the debug log. Safe to call more than once.
func (b *Bundle) Finalize() error {
	b.finalizeMu.Lock()
	defer b.finalizeMu.Unlock()
	if b.finalized {
		return nil
	}
	b.finalized = true

	var errs []error

	// Resource collection stops first, while providers are still running:
	// their diagnostics are read from the live processes.
	if b.res != nil {
		line, err := b.res.finish(b.Dir)
		if err != nil {
			errs = append(errs, errors.Wrap(err, "resources"))
		}
		b.resourceLine = line
	}
	// After resource collection, which stops the providers' diagnostics and
	// with it their debug logging.
	providers.SetProviderOutput(nil)

	if err := b.writeManifest(); err != nil {
		errs = append(errs, errors.Wrap(err, "manifest"))
	}
	if err := b.writeProviders(); err != nil {
		errs = append(errs, errors.Wrap(err, "providers"))
	}

	log.Debug().Str("dir", b.Dir).Msg("support bundle collection finished")

	// Restore global state.
	logger.DumpLocal = b.prevDump
	log.Logger = b.prevLogger
	zerolog.SetGlobalLevel(b.prevLevel)

	if b.logFile != nil {
		if err := b.logFile.Close(); err != nil {
			errs = append(errs, errors.Wrap(err, "close log"))
		}
	}

	// Pack the bundle into a single .tar.gz for easy sharing, then drop the
	// directory. On failure we keep the directory so the collected data isn't
	// lost, and leave Archive empty so callers announce the directory instead.
	archivePath := b.Dir + ".tar.gz"
	if err := archiveDir(b.Dir, archivePath); err != nil {
		errs = append(errs, errors.Wrap(err, "archive"))
		_ = os.Remove(archivePath) // discard any partial archive
	} else {
		b.Archive = archivePath
		if err := os.RemoveAll(b.Dir); err != nil {
			errs = append(errs, errors.Wrap(err, "cleanup bundle dir"))
		}
	}

	if len(errs) > 0 {
		msgs := make([]string, len(errs))
		for i, e := range errs {
			msgs[i] = e.Error()
		}
		return errors.New("support bundle finalize encountered errors: " + strings.Join(msgs, "; "))
	}
	return nil
}

// Manifest is the metadata blob written to manifest.json.
type Manifest struct {
	CreatedAt  time.Time `json:"created_at"`
	CnspecInfo string    `json:"cnspec"`
	CnquerySDK string    `json:"cnquery_sdk"`
	GoVersion  string    `json:"go_version"`
	OS         string    `json:"os"`
	Arch       string    `json:"arch"`
	Hostname   string    `json:"hostname,omitempty"`
	Args       []string  `json:"args,omitempty"`
	Features   []string  `json:"features,omitempty"`
	// Extended records that profiling and per-query memory readings were on,
	// which makes the scan slower than it would otherwise be.
	Extended bool              `json:"extended"`
	Env      map[string]string `json:"env"`
}

func (b *Bundle) writeManifest() error {
	host, _ := os.Hostname()

	m := Manifest{
		CreatedAt:  b.started,
		CnspecInfo: cnspec.Info(),
		CnquerySDK: mql.Info(),
		GoVersion:  runtime.Version(),
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		Hostname:   host,
		Args:       b.Args,
		Features:   b.Features,
		Extended:   b.Extended,
		Env:        collectRelevantEnv(),
	}

	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return reportfile.WriteFile(filepath.Join(b.Dir, "manifest.json"), raw)
}

// loggedEnvVars is the curated list of environment variables we record in
// the manifest. We deliberately do NOT dump os.Environ() — it may contain
// credentials.
var loggedEnvVars = []string{
	"DEBUG", "TRACE", "MONDOO_CONFIG_PATH", "MONDOO_CONFIG_HOME",
	"MONDOO_HOME", "MONDOO_AUTO_UPDATE", "NO_COLOR", "HTTP_PROXY",
	"HTTPS_PROXY", "NO_PROXY", "MEM_DEBUG", "MONDOO_UPSTREAM_RETRY",
	// Which implementation of Windows resources ran: native or PowerShell.
	"MONDOO_WINDOWS_NATIVE", "MONDOO_FEATURES", "GOMAXPROCS", "GOMEMLIMIT",
}

func collectRelevantEnv() map[string]string {
	out := map[string]string{}
	for _, k := range loggedEnvVars {
		if v, ok := os.LookupEnv(k); ok {
			if k == "HTTP_PROXY" || k == "HTTPS_PROXY" {
				v = redactProxy(v)
			}
			out[k] = v
		}
	}
	return out
}

// ProvidersDoc is the on-disk shape of providers.json.
type ProvidersDoc struct {
	Providers []ProviderEntry `json:"providers"`
}

type ProviderEntry struct {
	Name       string   `json:"name"`
	Version    string   `json:"version"`
	ID         string   `json:"id,omitempty"`
	Connectors []string `json:"connectors,omitempty"`
	Path       string   `json:"path,omitempty"`
	Builtin    bool     `json:"builtin"`
}

func (b *Bundle) writeProviders() error {
	all, err := providers.ListAll()
	if err != nil {
		entry := struct {
			Error string `json:"error"`
		}{Error: err.Error()}
		raw, _ := json.MarshalIndent(entry, "", "  ")
		return reportfile.WriteFile(filepath.Join(b.Dir, "providers.json"), raw)
	}

	doc := ProvidersDoc{}
	for _, p := range all {
		if p == nil {
			continue
		}
		connectors := make([]string, 0, len(p.Connectors))
		for _, c := range p.Connectors {
			connectors = append(connectors, c.Name)
		}
		doc.Providers = append(doc.Providers, ProviderEntry{
			Name:       p.Name,
			Version:    p.Version,
			ID:         p.ID,
			Connectors: connectors,
			Path:       p.Path,
			Builtin:    !p.HasBinary,
		})
	}

	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return reportfile.WriteFile(filepath.Join(b.Dir, "providers.json"), raw)
}
