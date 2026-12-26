// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"bytes"
	"io"
	"regexp"
	"strconv"
	"sync"
	"time"
	"unicode"

	"github.com/rs/zerolog"
	"go.mondoo.com/mql/providers"
)

// debugLog is debug.log. cnspec's own log events and the lines provider
// processes print reach it from different goroutines, so every write takes
// one lock and is a whole line, and nothing is written after Close.
//
// Provider lines are written as
//
//	2026-12-17T14:17:20.944555+01:00 [provider os 14.0.0 pid=4242] DBG local> run command ...
//
// The time is when cnspec read the line: a provider prints its log without
// timestamps, and its lines reach cnspec through a pipe within milliseconds.
// Lines of cnspec's own log have no bracket after the time.
type debugLog struct {
	mu     sync.Mutex
	w      io.Writer
	closer io.Closer
	closed bool
	buf    []byte
	now    func() time.Time
	// terminalLevel is the log level the user asked for. Provider debug and
	// trace lines below it go to debug.log only: the provider prints them
	// because the bundle raised its level, and the terminal did not show
	// them before.
	terminalLevel zerolog.Level
}

// debugLogTime is the time format of every line in debug.log: RFC 3339 with
// microseconds, fixed width so lines from both sources line up.
const debugLogTime = "2006-01-02T15:04:05.000000Z07:00"

func newDebugLog(w io.WriteCloser, terminalLevel zerolog.Level) *debugLog {
	return &debugLog{w: w, closer: w, now: time.Now, terminalLevel: terminalLevel}
}

// debugLogHeader opens debug.log, so a reader knows how to tell the two
// sources apart.
const debugLogHeader = "# cnspec support bundle debug log. Lines with a [provider <name> <version> pid=<pid>] prefix\n" +
	"# were printed by that provider process; the time on them is when cnspec read them.\n" +
	"# All other lines are cnspec's own log.\n"

func (d *debugLog) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return len(p), nil
	}
	return d.w.Write(p)
}

// ansiEscape matches the terminal color sequences providers print on Linux
// and macOS.
var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

// credentialName matches the end of a field name whose value is a credential.
const credentialName = `(?:token|password|passwd|passphrase|secret|authorization|api[_-]?key|private[_-]?key|access[_-]?key)`

var (
	// credentialField matches such a field as providers log it, token=value or
	// token="some value", also inside a logged command line.
	credentialField = regexp.MustCompile(`(?i)(` + credentialName + `=)(?:"(?:[^"\\]|\\.)*"|\\+"[^"\\]*|[^\s"\\]+)`)
	// credentialJSON matches such a field in a logged JSON document, whose quotes
	// can be escaped: "TokenValue":"value".
	credentialJSON = regexp.MustCompile(`(?i)(` + credentialName + `(?:value)?\\*"\s*:\s*\\*")[^"\\]+`)
)

// cleanProviderLine replaces the values of credential fields with a placeholder,
// because the bundle is made to be passed on, and removes control characters except
// tab, so that debug.log is plain text.
func cleanProviderLine(line []byte) []byte {
	line = bytes.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\t' {
			return -1
		}
		return r
	}, line)
	line = credentialField.ReplaceAll(line, []byte("${1}[redacted]"))
	return credentialJSON.ReplaceAll(line, []byte("${1}[redacted]"))
}

// providerLine writes one line a provider process printed, and says whether
// the terminal gets it too. It is the providers.ProviderOutputFunc the
// bundle installs.
func (d *debugLog) providerLine(p providers.ProviderProcess, raw []byte) (toTerminal bool) {
	line := bytes.TrimSpace(ansiEscape.ReplaceAll(raw, nil))
	line = cleanProviderLine(line)
	toTerminal = providerLineLevel(line) >= d.terminalLevel
	if len(line) == 0 {
		return toTerminal
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return toTerminal
	}
	b := d.buf[:0]
	b = d.now().AppendFormat(b, debugLogTime)
	b = append(b, " [provider "...)
	if p.Name != "" {
		b = append(b, p.Name...)
	} else {
		b = append(b, "unknown"...)
	}
	if p.Version != "" {
		b = append(b, ' ')
		b = append(b, p.Version...)
	}
	if p.Pid != 0 {
		b = append(b, " pid="...)
		b = strconv.AppendInt(b, int64(p.Pid), 10)
	}
	b = append(b, "] "...)
	b = append(b, line...)
	b = append(b, '\n')
	_, _ = d.w.Write(b)
	// Keep the buffer unless one long line grew it far past a usual line.
	if cap(b) <= 64*1024 {
		d.buf = b
	}
	return toTerminal
}

// providerLineLevel reads the level of a provider log line from the marker
// mql's compact log writer starts it with. Only debug and trace are told
// apart: they are the levels a provider prints because the bundle raised
// its level. Any other line, a panic included, counts as a warning, so it
// always reaches the terminal.
func providerLineLevel(line []byte) zerolog.Level {
	switch {
	case bytes.HasPrefix(line, []byte("DBG ")):
		return zerolog.DebugLevel
	case bytes.HasPrefix(line, []byte("TRC ")):
		return zerolog.TraceLevel
	default:
		return zerolog.WarnLevel
	}
}

// Close closes the file. Writes after it are dropped, so a provider line
// that arrives while the bundle finalizes cannot write to a closed file.
func (d *debugLog) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil
	}
	d.closed = true
	return d.closer.Close()
}
