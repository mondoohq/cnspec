// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql/providers"
)

func TestDebugLog_ProviderLinesAreMarkedWithTheirProvider(t *testing.T) {
	resetGlobals(t)
	// cnspec's default; the bundle raises it to debug.
	zerolog.SetGlobalLevel(zerolog.InfoLevel)
	b, err := New(filepath.Join(t.TempDir(), "bundle"))
	require.NoError(t, err)
	_, err = b.Activate(context.Background())
	require.NoError(t, err)

	os := providers.ProviderProcess{Name: "os", Version: "14.0.0", Pid: 4242}
	// Providers color the level on Linux and macOS. The test runs at info,
	// so debug lines are for debug.log only.
	assert.False(t, b.logFile.providerLine(os, []byte(" \x1b[36mDBG\x1b[0m local> run command \x1b[2mcommand=\x1b[0muname")))
	assert.True(t, b.logFile.providerLine(providers.ProviderProcess{}, []byte("panic: boom")))
	assert.True(t, b.logFile.providerLine(os, []byte("   ")))
	log.Debug().Msg("cnspec's own line")

	require.NoError(t, b.Finalize())
	// Lines arriving after the bundle closed its log are dropped.
	b.logFile.providerLine(os, []byte("DBG too late"))

	contents := readTarGz(t, b.Archive)[filepath.Base(b.Dir)+"/debug.log"]
	assert.True(t, strings.HasPrefix(contents, debugLogHeader), "debug.log starts with the header explaining its prefixes")
	assert.Regexp(t, `(?m)^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d+(Z|[+-]\d\d:\d\d) \[provider os 14\.0\.0 pid=4242\] DBG local> run command command=uname$`, contents)
	assert.Contains(t, contents, " [provider unknown] panic: boom\n")
	assert.NotContains(t, contents, "\x1b")
	assert.NotContains(t, contents, "too late")
	body := strings.TrimPrefix(contents, debugLogHeader)
	assert.Equal(t, 2, strings.Count(body, "[provider "), "blank lines are skipped")
	// cnspec's own lines carry sub-second times too, so the two sources
	// interleave in order.
	assert.Regexp(t, `(?m)^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d+(Z|[+-]\d\d:\d\d) DBG cnspec's own line$`, contents)
}

// The terminal gets a provider line only if the level the user asked for
// would have shown it; every line goes to debug.log.
func TestDebugLog_TerminalGetsWhatTheUserAskedFor(t *testing.T) {
	os := providers.ProviderProcess{Name: "os", Pid: 1}
	lines := map[string][]byte{
		"trace": []byte("TRC detail"),
		"debug": []byte("\x1b[36mDBG\x1b[0m local> run command uname"),
		"info":  []byte("\x1b[32m→\x1b[0m connected"),
		"warn":  []byte("! ports> lsof lists only the scanning user's sockets"),
		"error": []byte("x failed"),
		"plain": []byte("goroutine 1 [running]:"),
	}
	cases := []struct {
		level zerolog.Level
		shown []string
	}{
		{zerolog.InfoLevel, []string{"info", "warn", "error", "plain"}},
		{zerolog.DebugLevel, []string{"debug", "info", "warn", "error", "plain"}},
		{zerolog.TraceLevel, []string{"trace", "debug", "info", "warn", "error", "plain"}},
	}
	for _, c := range cases {
		t.Run(c.level.String(), func(t *testing.T) {
			var file bytes.Buffer
			d := newDebugLog(nopCloser{&file}, c.level)
			var shown []string
			for _, name := range []string{"trace", "debug", "info", "warn", "error", "plain"} {
				if d.providerLine(os, lines[name]) {
					shown = append(shown, name)
				}
			}
			assert.Equal(t, c.shown, shown)
			assert.Equal(t, 6, strings.Count(file.String(), "[provider os pid=1]"), "debug.log gets every line")
		})
	}
}

// The bundle is passed on and read in a terminal.
func TestDebugLog_ProviderLinesArePlainAndWithoutCredentials(t *testing.T) {
	// Synthetic: no real provider line, the values stand in for credentials.
	tests := []struct{ name, line, want string }{
		{"title sequence", "DBG name=a\x1b]0;title\x07b", "DBG name=a]0;titleb"},
		{"private mode sequence", "DBG a\x1b[?25lb", "DBG a[?25lb"},
		{"carriage return and C1", "DBG a\rb\u009bc\td", "DBG abc\td"},
		{"field", "DBG add bearer authentication token=s3cret ref=x", "DBG add bearer authentication token=[redacted] ref=x"},
		{"colored field", "DBG add \x1b[36mtoken=\x1b[0ms3cret", "DBG add token=[redacted]"},
		{"quoted field", `DBG a client_secret="s3c \"ret" b=c`, `DBG a client_secret=[redacted] b=c`},
		{"environment name", "DBG run command=\"API_KEY=s3cret run\"", "DBG run command=\"API_KEY=[redacted] run\""},
		{"escaped quotes", `DBG run command="x --password=\"s3cret\" y"`, `DBG run command="x --password=[redacted]\" y"`},
		{"JSON", `DBG cmd="plugin '{\"SessionId\":\"id-1\",\"TokenValue\":\"s3cret\"}'"`, `DBG cmd="plugin '{\"SessionId\":\"id-1\",\"TokenValue\":\"[redacted]\"}'"`},
		{"other fields", "DBG tokens=5 keys=3 authentication=token", "DBG tokens=5 keys=3 authentication=token"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var file bytes.Buffer
			d := newDebugLog(nopCloser{&file}, zerolog.InfoLevel)
			d.providerLine(providers.ProviderProcess{Name: "os"}, []byte(tt.line))
			_, got, _ := strings.Cut(file.String(), "[provider os] ")
			assert.Equal(t, tt.want+"\n", got)
		})
	}
}

type nopCloser struct{ *bytes.Buffer }

func (nopCloser) Close() error { return nil }
