// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/scandump"
	"go.mondoo.com/mql/logger"
)

// readTarGz reads every regular-file entry from a .tar.gz into a map keyed by
// the archive entry name (forward-slash paths, e.g. "<bundle>/manifest.json").
func readTarGz(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()

	gz, err := gzip.NewReader(f)
	require.NoError(t, err)
	defer gz.Close()

	out := map[string]string{}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		data, err := io.ReadAll(tr)
		require.NoError(t, err)
		out[hdr.Name] = string(data)
	}
	return out
}

// resetGlobals saves and restores the package-level state that Activate
// mutates so sequential tests don't interfere.
func resetGlobals(t *testing.T) {
	t.Helper()
	prevDump := logger.DumpLocal
	prevLogger := log.Logger
	prevLevel := zerolog.GlobalLevel()
	t.Cleanup(func() {
		logger.DumpLocal = prevDump
		log.Logger = prevLogger
		zerolog.SetGlobalLevel(prevLevel)
	})
}

func TestNew_DefaultPath_CreatesTimestampedDir(t *testing.T) {
	prevWd, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(t.TempDir()))
	t.Cleanup(func() { _ = os.Chdir(prevWd) })

	b, err := New("")
	require.NoError(t, err)

	info, err := os.Stat(b.Dir)
	require.NoError(t, err)
	assert.True(t, info.IsDir())
	assert.True(t, strings.HasPrefix(filepath.Base(b.Dir), "cnspec-support-bundle-"),
		"default path should include the cnspec-support-bundle prefix; got %q", b.Dir)
}

func TestNew_ExplicitPath_IsUsedVerbatim(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "my-bundle")

	b, err := New(target)
	require.NoError(t, err)
	assert.Equal(t, target, b.Dir)

	info, err := os.Stat(target)
	require.NoError(t, err)
	assert.True(t, info.IsDir())
}

// The directory can be one that others use, such as /tmp, or hold files of the
// user. It keeps its mode and its content; the bundle gets a directory in it.
func TestNew_ExistingDirIsLeftAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no permission bits")
	}
	for name, mode := range map[string]os.FileMode{"shared": 0o777 | os.ModeSticky, "private": 0o700} {
		t.Run(name, func(t *testing.T) {
			resetGlobals(t)
			dir := filepath.Join(t.TempDir(), "dir")
			require.NoError(t, os.Mkdir(dir, 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "mine"), []byte("keep"), 0o644))
			require.NoError(t, os.Chmod(dir, mode))

			b, err := New(dir)
			require.NoError(t, err)
			assert.Equal(t, dir, filepath.Dir(b.Dir))
			_, err = b.Activate(context.Background())
			require.NoError(t, err)
			require.NoError(t, b.Finalize())

			info, err := os.Stat(dir)
			require.NoError(t, err)
			assert.Equal(t, mode, info.Mode()&^os.ModeDir)
			kept, err := os.ReadFile(filepath.Join(dir, "mine"))
			require.NoError(t, err)
			assert.Equal(t, "keep", string(kept))
			assert.NoDirExists(t, b.Dir)
			assert.FileExists(t, b.Archive)
		})
	}
}

// Scripts create a directory with mktemp -d and expect <dir>.tar.gz.
func TestNew_EmptyPrivateDirIsUsedVerbatim(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dir")
	require.NoError(t, os.Mkdir(dir, 0o700))
	b, err := New(dir)
	require.NoError(t, err)
	assert.Equal(t, dir, b.Dir)
}

func TestActivate_AttachesScandumpRunToContext(t *testing.T) {
	resetGlobals(t)
	zerolog.SetGlobalLevel(zerolog.InfoLevel)
	logger.DumpLocal = ""

	dir := t.TempDir()
	b, err := New(filepath.Join(dir, "bundle"))
	require.NoError(t, err)

	ctx, err := b.Activate(context.Background())
	require.NoError(t, err)
	defer func() { _ = b.Finalize() }()

	assert.True(t, scandump.Active(ctx),
		"Activate must return a ctx that carries a scandump.Run")
	assert.Equal(t, zerolog.DebugLevel, zerolog.GlobalLevel(),
		"Activate must force debug level so dump helpers fire")
	assert.True(t, strings.HasSuffix(logger.DumpLocal, "mondoo-debug-"),
		"DumpLocal should be set so cnquery-side dumps land in the bundle; got %q", logger.DumpLocal)
	assert.True(t, strings.Contains(logger.DumpLocal, "debug"),
		"DumpLocal must point inside the bundle's debug/ subdirectory; got %q", logger.DumpLocal)
}

func TestActivate_DoesNotLowerVerbosityIfTraceAlready(t *testing.T) {
	resetGlobals(t)
	zerolog.SetGlobalLevel(zerolog.TraceLevel)

	dir := t.TempDir()
	b, err := New(filepath.Join(dir, "bundle"))
	require.NoError(t, err)
	_, err = b.Activate(context.Background())
	require.NoError(t, err)
	defer func() { _ = b.Finalize() }()

	assert.Equal(t, zerolog.TraceLevel, zerolog.GlobalLevel(),
		"Activate must not downgrade from trace to debug")
}

func TestActivate_TeesLogsToFileWithTimestamps(t *testing.T) {
	resetGlobals(t)

	dir := t.TempDir()
	b, err := New(filepath.Join(dir, "bundle"))
	require.NoError(t, err)
	_, err = b.Activate(context.Background())
	require.NoError(t, err)

	log.Debug().Str("k", "v").Msg("hello support bundle")

	require.NoError(t, b.Finalize())

	entries := readTarGz(t, b.Archive)
	contents := entries[filepath.Base(b.Dir)+"/debug.log"]
	assert.Contains(t, contents, "hello support bundle")
	assert.Contains(t, contents, "k=v")
	// RFC3339Nano timestamps always include "T".
	assert.Contains(t, contents, "T", "expected an RFC3339Nano timestamp in the log file")
}

func TestFinalize_RestoresGlobalsAndIsIdempotent(t *testing.T) {
	resetGlobals(t)
	zerolog.SetGlobalLevel(zerolog.WarnLevel)
	logger.DumpLocal = "/preset-prefix-"
	originalLogger := log.Logger

	dir := t.TempDir()
	b, err := New(filepath.Join(dir, "bundle"))
	require.NoError(t, err)
	_, err = b.Activate(context.Background())
	require.NoError(t, err)

	require.NoError(t, b.Finalize())
	assert.Equal(t, "/preset-prefix-", logger.DumpLocal, "DumpLocal must be restored")
	assert.Equal(t, zerolog.WarnLevel, zerolog.GlobalLevel(), "global level must be restored")
	assert.Equal(t, originalLogger, log.Logger, "log.Logger must be restored")

	// Second call is a no-op.
	require.NoError(t, b.Finalize())
}

func TestFinalize_WritesManifestAndProviders(t *testing.T) {
	resetGlobals(t)

	dir := t.TempDir()
	b, err := New(filepath.Join(dir, "bundle"))
	require.NoError(t, err)
	b.Args = []string{"cnspec", "scan", "local", "--collect-support-bundle"}
	_, err = b.Activate(context.Background())
	require.NoError(t, err)
	require.NoError(t, b.Finalize())

	entries := readTarGz(t, b.Archive)
	name := filepath.Base(b.Dir)

	raw, ok := entries[name+"/manifest.json"]
	require.True(t, ok, "tarball should contain manifest.json")
	var m Manifest
	require.NoError(t, json.Unmarshal([]byte(raw), &m))
	assert.NotEmpty(t, m.CnspecInfo)
	assert.NotEmpty(t, m.CnquerySDK)
	assert.NotEmpty(t, m.GoVersion)
	assert.NotEmpty(t, m.OS)
	assert.NotEmpty(t, m.Arch)
	assert.Equal(t, []string{"cnspec", "scan", "local", "--collect-support-bundle"}, m.Args)
	assert.False(t, m.CreatedAt.IsZero())

	pRaw, ok := entries[name+"/providers.json"]
	require.True(t, ok, "tarball should contain providers.json")
	assert.NotEmpty(t, pRaw, "providers.json should be written even when no providers configured")
}

func TestFinalize_DoesNotLeakCredentialEnvVars(t *testing.T) {
	resetGlobals(t)

	t.Setenv("AWS_SECRET_ACCESS_KEY", "should-not-leak")
	t.Setenv("DEBUG", "1")

	dir := t.TempDir()
	b, err := New(filepath.Join(dir, "bundle"))
	require.NoError(t, err)
	_, err = b.Activate(context.Background())
	require.NoError(t, err)
	require.NoError(t, b.Finalize())

	entries := readTarGz(t, b.Archive)
	contents := entries[filepath.Base(b.Dir)+"/manifest.json"]
	assert.NotContains(t, contents, "AWS_SECRET_ACCESS_KEY",
		"manifest must NOT dump arbitrary env vars — only the curated list")
	assert.NotContains(t, contents, "should-not-leak")
	assert.Contains(t, contents, `"DEBUG": "1"`,
		"manifest should record DEBUG since it's on the curated env-var list")
}

func TestFinalizeAndAnnounce_NilSafe(t *testing.T) {
	var b *Bundle
	b.FinalizeAndAnnounce(io.Discard) // must not panic
}

func TestFinalizeAndAnnounce_PrintsPathOnce(t *testing.T) {
	resetGlobals(t)

	dir := t.TempDir()
	b, err := New(filepath.Join(dir, "bundle"))
	require.NoError(t, err)
	_, err = b.Activate(context.Background())
	require.NoError(t, err)

	var buf bytes.Buffer
	b.FinalizeAndAnnounce(&buf)
	b.FinalizeAndAnnounce(&buf)

	count := strings.Count(buf.String(), "support bundle written to:")
	assert.Equal(t, 1, count, "path should only be announced once across multiple FinalizeAndAnnounce calls")
	assert.Contains(t, buf.String(), b.Archive,
		"announce should point at the tarball, not the removed directory")
	assert.True(t, strings.HasSuffix(b.Archive, ".tar.gz"))
}

func TestFinalize_ArchivesAndRemovesDir(t *testing.T) {
	resetGlobals(t)

	dir := t.TempDir()
	b, err := New(filepath.Join(dir, "bundle"))
	require.NoError(t, err)
	_, err = b.Activate(context.Background())
	require.NoError(t, err)
	require.NoError(t, b.Finalize())

	assert.Equal(t, b.Dir+".tar.gz", b.Archive, "Archive should be the sibling .tar.gz of the bundle dir")

	info, err := os.Stat(b.Archive)
	require.NoError(t, err, "tarball should exist after finalize")
	assert.Greater(t, info.Size(), int64(0), "tarball should not be empty")

	_, err = os.Stat(b.Dir)
	assert.True(t, os.IsNotExist(err), "bundle directory should be removed once archived")

	entries := readTarGz(t, b.Archive)
	name := filepath.Base(b.Dir)
	_, ok := entries[name+"/manifest.json"]
	assert.True(t, ok, "tarball should contain manifest.json under the bundle dir")
	_, ok = entries[name+"/providers.json"]
	assert.True(t, ok, "tarball should contain providers.json under the bundle dir")
}

func TestArchiveDir_PreservesTreeAndContent(t *testing.T) {
	src := filepath.Join(t.TempDir(), "cnspec-support-bundle-xyz")
	require.NoError(t, os.MkdirAll(filepath.Join(src, "debug", "webserver"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "manifest.json"), []byte(`{"ok":true}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(src, "debug", "report.json"), []byte("report"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(src, "debug", "webserver", "resolvedPolicy.json"), []byte("policy"), 0o644))

	dest := src + ".tar.gz"
	require.NoError(t, archiveDir(src, dest))

	entries := readTarGz(t, dest)
	assert.Equal(t, `{"ok":true}`, entries["cnspec-support-bundle-xyz/manifest.json"])
	assert.Equal(t, "report", entries["cnspec-support-bundle-xyz/debug/report.json"])
	assert.Equal(t, "policy", entries["cnspec-support-bundle-xyz/debug/webserver/resolvedPolicy.json"])
}

func TestBundle_IsOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no permission bits")
	}
	resetGlobals(t)

	dir := filepath.Join(t.TempDir(), "bundle")
	// A link where the archive goes.
	target := filepath.Join(t.TempDir(), "target")
	require.NoError(t, os.WriteFile(target, []byte("keep"), 0o644))
	require.NoError(t, os.Symlink(target, dir+".tar.gz"))

	b, err := New(dir)
	require.NoError(t, err)
	_, err = b.Activate(context.Background())
	require.NoError(t, err)
	require.NoError(t, b.writeManifest())
	require.NoError(t, b.writeProviders())
	for _, name := range []string{"", "debug", "debug.log", "manifest.json", "providers.json", "resources.jsonl"} {
		info, err := os.Stat(filepath.Join(dir, name))
		require.NoError(t, err)
		assert.Zero(t, info.Mode().Perm()&0o077, "%q is readable by others: %v", name, info.Mode())
	}

	require.NoError(t, b.Finalize())
	info, err := os.Lstat(b.Archive)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode())
	kept, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "keep", string(kept), "the archive must not be written through a link")
}

func TestActivate_DumpsLandInDebugSubdir(t *testing.T) {
	resetGlobals(t)

	dir := t.TempDir()
	b, err := New(filepath.Join(dir, "bundle"))
	require.NoError(t, err)
	ctx, err := b.Activate(context.Background())
	require.NoError(t, err)
	defer func() { _ = b.Finalize() }()

	// Run-level dump
	scandump.JSON(ctx, "run-level", map[string]int{"x": 1})
	// Per-asset dump
	ctx2, _, err := scandump.WithAsset(ctx, "webserver")
	require.NoError(t, err)
	scandump.JSON(ctx2, "report", map[string]int{"y": 2})

	debugDir := filepath.Join(b.Dir, "debug")
	_, err = os.Stat(filepath.Join(debugDir, "run-level.json"))
	assert.NoError(t, err, "run-level dump should land under <bundle>/debug/")
	_, err = os.Stat(filepath.Join(debugDir, "webserver", "report.json"))
	assert.NoError(t, err, "per-asset dump should land under <bundle>/debug/<asset>/")
}

func TestFatal_LandsInDebugLogAndFinalizes(t *testing.T) {
	resetGlobals(t)
	exited := false
	prevExit := zerolog.FatalExitFunc
	zerolog.FatalExitFunc = func() { exited = true }
	t.Cleanup(func() { zerolog.FatalExitFunc = prevExit })

	dir := t.TempDir()
	b, err := New(filepath.Join(dir, "bundle"))
	require.NoError(t, err)
	_, err = b.Activate(context.Background())
	require.NoError(t, err)
	b.HookFatal()

	log.Fatal().Str("error", "could not load file").Msg("failed to resolve policies")
	require.True(t, exited)

	require.NotEmpty(t, b.Archive, "a Fatal event finalizes the bundle")
	entries := readTarGz(t, b.Archive)
	contents := entries[filepath.Base(b.Dir)+"/debug.log"]
	assert.Contains(t, contents, "failed to resolve policies")
	assert.Contains(t, contents, "could not load file")
	assert.Contains(t, entries, filepath.Base(b.Dir)+"/resources-summary.json")
}

func TestActivate_WritesResourceFiles(t *testing.T) {
	resetGlobals(t)
	dir := t.TempDir()
	b, err := New(filepath.Join(dir, "bundle"))
	require.NoError(t, err)
	_, err = b.Activate(context.Background())
	require.NoError(t, err)

	var out bytes.Buffer
	b.FinalizeAndAnnounce(&out)
	assert.Contains(t, out.String(), "resource usage: cnspec and its processes used")

	entries := readTarGz(t, b.Archive)
	base := filepath.Base(b.Dir)
	require.Contains(t, entries, base+"/resources.jsonl")
	require.Contains(t, entries, base+"/resources-summary.json")
	require.Contains(t, entries, base+"/providers-diagnostics.json")
	assert.NotContains(t, entries, base+"/profiles/", "profiles are only written by an extended bundle")

	var sum map[string]any
	require.NoError(t, json.Unmarshal([]byte(entries[base+"/resources-summary.json"]), &sum))
	assert.Contains(t, sum, "findings")

	var m Manifest
	require.NoError(t, json.Unmarshal([]byte(entries[base+"/manifest.json"]), &m))
	assert.False(t, m.Extended)
}

func TestActivate_ExtendedWritesProfiles(t *testing.T) {
	resetGlobals(t)
	dir := t.TempDir()
	b, err := New(filepath.Join(dir, "bundle"))
	require.NoError(t, err)
	b.Extended = true
	_, err = b.Activate(context.Background())
	require.NoError(t, err)
	require.NoError(t, b.Finalize())

	entries := readTarGz(t, b.Archive)
	base := filepath.Base(b.Dir)
	var profiles []string
	for name := range entries {
		if strings.HasPrefix(name, base+"/profiles/") {
			profiles = append(profiles, strings.TrimPrefix(name, base+"/profiles/"))
		}
	}
	assert.Contains(t, profiles, "README.txt")
	assert.Len(t, profiles, 3, "cnspec's CPU and final heap profile, and the README: %v", profiles)
	var diag diagnosticsDoc
	require.NoError(t, json.Unmarshal([]byte(entries[base+"/providers-diagnostics.json"]), &diag))
	require.NotEmpty(t, diag.Processes)
	self := diag.Processes[len(diag.Processes)-1]
	require.NotNil(t, self.Profile, "cnspec's CPU profile is broken down")
	assert.Empty(t, self.Profile.Error)
	assert.True(t, strings.HasPrefix(self.Profile.File, "profiles/cnspec-"), self.Profile.File)
	var m Manifest
	require.NoError(t, json.Unmarshal([]byte(entries[base+"/manifest.json"]), &m))
	assert.True(t, m.Extended)
}
