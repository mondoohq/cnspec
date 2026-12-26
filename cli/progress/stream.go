// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package progress

import (
	"encoding/json"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cockroachdb/errors"
	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/internal/reportfile"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
)

// StreamEnvVar names the destination for the machine-readable scan progress
// stream. It is read by the scanner when it builds its progress reporter.
//
// A parent process that runs `cnspec scan` as a child sets it to either:
//
//	/path/to/file    an absolute or relative path. A named pipe (FIFO) works
//	                 and is usually what a live consumer wants; a regular file
//	                 is truncated on open. A symlink is refused, except for
//	                 names such as /dev/stdout and /dev/fd/3.
//	fd:3             a file descriptor the parent passed down, e.g. via
//	                 exec.Cmd.ExtraFiles (the first extra file is fd 3).
//
// An environment variable rather than a flag, so a supervising process can
// enable it without rewriting the child's command line; it is also separate
// from -o/--output-target, which describe the report, not progress.
const StreamEnvVar = "MONDOO_PROGRESS_STREAM"

// StreamVersion is the schema version reported by the scan_start event.
// Bump it when the meaning of an existing field changes; adding a new field
// or a new event type is backwards compatible and does not need a bump.
const StreamVersion = 1

// Event names emitted on the stream.
const (
	EventScanStart     = "scan_start"
	EventDiscovered    = "discovered"
	EventFiltered      = "filtered"
	EventAssetAdded    = "asset_added"
	EventAssetProgress = "asset_progress"
	EventAssetScore    = "asset_score"
	EventAssetDone     = "asset_done"
	EventScanDone      = "scan_done"
)

// Terminal states reported by an asset_done event.
const (
	StateCompleted     = "completed"
	StateErrored       = "errored"
	StateNotApplicable = "not_applicable"
)

// StreamEvent is one line of the NDJSON progress stream.
//
// Every line is a complete JSON object followed by a single newline, so a
// consumer can read it with a line scanner as the scan runs. Every line has
// seq, time and event; beyond those, each event carries exactly the fields
// listed for it below, always present even when zero, and no others.
//
//	scan_start      version
//	discovered      count, discovered   (count = this batch, discovered = running total)
//	filtered        count, filtered
//	asset_added     index, name, platform, num
//	asset_progress  index, num, percent (0..1, emitted when the whole percent changes)
//	asset_score     index, num, score
//	asset_done      index, num, state, score, done, total, duration_ms
//	scan_done       total, done, completed, errored, not_applicable,
//	                discovered, filtered, duration_ms
//
// `index` is the asset's primary platform ID — the same key the scanner uses
// internally — and `num` is its 1-based position in the order assets were
// announced. `total` is the number of assets known at the time of the event;
// assets are discovered while the scan runs, so it can grow. On asset_done,
// `score` is the last score reported for the asset ("" if none) and
// `duration_ms` counts from its first progress event (0 if it reported none).
type StreamEvent struct {
	Seq   uint64 `json:"seq"`
	Time  string `json:"time"`
	Event string `json:"event"`

	Version int `json:"version"`

	Index    string  `json:"index"`
	Name     string  `json:"name"`
	Platform string  `json:"platform"`
	Num      int     `json:"num"`
	Percent  float64 `json:"percent"`
	Score    string  `json:"score"`
	State    string  `json:"state"`

	Count         int `json:"count"`
	Total         int `json:"total"`
	Done          int `json:"done"`
	Completed     int `json:"completed"`
	Errored       int `json:"errored"`
	NotApplicable int `json:"not_applicable"`
	Discovered    int `json:"discovered"`
	Filtered      int `json:"filtered"`

	DurationMs int64 `json:"duration_ms"`
}

// MarshalJSON writes only the fields that belong to e.Event, zero values
// included: omitempty would drop legitimate zeros such as "percent":0.
func (e StreamEvent) MarshalJSON() ([]byte, error) {
	type header struct {
		Seq   uint64 `json:"seq"`
		Time  string `json:"time"`
		Event string `json:"event"`
	}
	h := header{Seq: e.Seq, Time: e.Time, Event: e.Event}

	switch e.Event {
	case EventScanStart:
		return json.Marshal(struct {
			header
			Version int `json:"version"`
		}{h, e.Version})
	case EventDiscovered:
		return json.Marshal(struct {
			header
			Count      int `json:"count"`
			Discovered int `json:"discovered"`
		}{h, e.Count, e.Discovered})
	case EventFiltered:
		return json.Marshal(struct {
			header
			Count    int `json:"count"`
			Filtered int `json:"filtered"`
		}{h, e.Count, e.Filtered})
	case EventAssetAdded:
		return json.Marshal(struct {
			header
			Index    string `json:"index"`
			Name     string `json:"name"`
			Platform string `json:"platform"`
			Num      int    `json:"num"`
		}{h, e.Index, e.Name, e.Platform, e.Num})
	case EventAssetProgress:
		return json.Marshal(struct {
			header
			Index   string  `json:"index"`
			Num     int     `json:"num"`
			Percent float64 `json:"percent"`
		}{h, e.Index, e.Num, e.Percent})
	case EventAssetScore:
		return json.Marshal(struct {
			header
			Index string `json:"index"`
			Num   int    `json:"num"`
			Score string `json:"score"`
		}{h, e.Index, e.Num, e.Score})
	case EventAssetDone:
		return json.Marshal(struct {
			header
			Index      string `json:"index"`
			Num        int    `json:"num"`
			Score      string `json:"score"`
			State      string `json:"state"`
			Total      int    `json:"total"`
			Done       int    `json:"done"`
			DurationMs int64  `json:"duration_ms"`
		}{h, e.Index, e.Num, e.Score, e.State, e.Total, e.Done, e.DurationMs})
	case EventScanDone:
		return json.Marshal(struct {
			header
			Total         int   `json:"total"`
			Done          int   `json:"done"`
			Completed     int   `json:"completed"`
			Errored       int   `json:"errored"`
			NotApplicable int   `json:"not_applicable"`
			Discovered    int   `json:"discovered"`
			Filtered      int   `json:"filtered"`
			DurationMs    int64 `json:"duration_ms"`
		}{h, e.Total, e.Done, e.Completed, e.Errored, e.NotApplicable, e.Discovered, e.Filtered, e.DurationMs})
	default:
		return nil, errors.Newf("unknown progress event %q", e.Event)
	}
}

type streamTask struct {
	num         int
	startedAt   time.Time
	lastPercent int // whole percent last emitted, -1 before the first progress event
	score       string
	done        bool
}

// streamProgress is a MultiProgress that writes NDJSON events instead of
// drawing a terminal UI. It is safe for concurrent use: the scanner runs a
// pipeline with configurable parallelism, so every method can be called from
// a different goroutine at the same time.
type streamProgress struct {
	mu     sync.Mutex
	out    io.Writer
	closer io.Closer
	now    func() time.Time

	seq       uint64
	startedAt time.Time
	order     []string
	tasks     map[string]*streamTask

	discovered    int
	filtered      int
	completed     int
	errored       int
	notApplicable int

	closed   bool
	writeErr error
}

// NewStream opens the progress stream target described by `target` (see
// StreamEnvVar for the accepted forms) and returns a MultiProgress that emits
// NDJSON to it.
func NewStream(target string) (*streamProgress, error) {
	w, err := openStreamTarget(target)
	if err != nil {
		return nil, err
	}
	s := NewStreamWriter(w)
	s.closer = w
	return s, nil
}

// NewStreamWriter returns an NDJSON progress reporter writing to w. The writer
// is not closed by Close; use NewStream when the stream owns its destination.
func NewStreamWriter(w io.Writer) *streamProgress {
	s := &streamProgress{
		out:   w,
		now:   time.Now,
		tasks: map[string]*streamTask{},
	}
	s.startedAt = s.now()
	// Written here, not in Open: the scanner calls Open from a goroutine that
	// can race the first AddTask.
	s.emit(StreamEvent{Event: EventScanStart, Version: StreamVersion})
	return s
}

func openStreamTarget(target string) (*os.File, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return nil, errors.New("empty progress stream target")
	}

	if rest, ok := strings.CutPrefix(target, "fd:"); ok {
		fd, err := strconv.Atoi(rest)
		if err != nil || fd < 0 {
			return nil, errors.Newf("invalid progress stream file descriptor %q", target)
		}
		// os.NewFile accepts any number; fail now, naming the fd, rather than
		// on the first write with an error that does not say which.
		f := os.NewFile(uintptr(fd), target)
		if _, err := f.Stat(); err != nil {
			// Close now so the finalizer cannot later close a reused number.
			_ = f.Close()
			return nil, errors.Wrapf(err, "progress stream file descriptor %d is not open", fd)
		}
		return f, nil
	}

	// Unbuffered: consumers read the stream while the scan runs.
	// A symlink at the path is refused, except for the /dev names of open files.
	f, err := reportfile.Create(target)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to open progress stream %q", target)
	}
	return f, nil
}

// emit serializes and writes one event. The whole line is handed to a single
// Write call while the lock is held, so events never interleave and a line is
// never written in halves.
func (s *streamProgress) emit(e StreamEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.emitLocked(e)
}

func (s *streamProgress) emitLocked(e StreamEvent) {
	if s.closed || s.out == nil || s.writeErr != nil {
		return
	}

	s.seq++
	e.Seq = s.seq
	e.Time = s.now().UTC().Format(time.RFC3339Nano)

	line, err := json.Marshal(&e)
	if err != nil {
		s.fail(errors.Wrap(err, "failed to encode progress event"))
		return
	}
	line = append(line, '\n')

	if _, err := s.out.Write(line); err != nil {
		s.fail(errors.Wrap(err, "failed to write progress event"))
	}
}

// fail records the first write failure and stops emitting: a broken progress
// stream must never fail the scan.
func (s *streamProgress) fail(err error) {
	s.writeErr = err
	log.Warn().Err(err).Msg("progress stream disabled")
}

// taskLocked returns the tracked task for index, announcing it first if the
// scanner reports on an asset it never added. Every index that appears on the
// stream has an asset_added event before it.
func (s *streamProgress) taskLocked(index string, asset *inventory.Asset) *streamTask {
	if t, ok := s.tasks[index]; ok {
		return t
	}

	s.order = append(s.order, index)
	t := &streamTask{num: len(s.order), lastPercent: -1}
	s.tasks[index] = t

	added := StreamEvent{Event: EventAssetAdded, Index: index, Num: t.num}
	if asset != nil {
		added.Name = asset.Name
		if asset.Platform != nil {
			added.Platform = asset.Platform.Name
		}
	}
	s.emitLocked(added)
	return t
}

func (s *streamProgress) Open() error {
	// NewStream already opened the destination and wrote scan_start.
	return nil
}

func (s *streamProgress) Discovered(count int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.discovered += count
	s.emitLocked(StreamEvent{Event: EventDiscovered, Count: count, Discovered: s.discovered})
}

func (s *streamProgress) Filtered(count int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.filtered += count
	s.emitLocked(StreamEvent{Event: EventFiltered, Count: count, Filtered: s.filtered})
}

func (s *streamProgress) AddTask(index string, asset *inventory.Asset) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.taskLocked(index, asset)
}

func (s *streamProgress) OnProgress(index string, percent float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	percent = min(max(percent, 0), 1)
	t := s.taskLocked(index, nil)
	if t.startedAt.IsZero() {
		t.startedAt = s.now()
	}

	// The executor reports progress per query, thousands of times per asset on
	// a large policy; one event per whole percent is all a display needs.
	whole := int(percent * 100)
	if whole == t.lastPercent {
		return
	}
	t.lastPercent = whole

	rounded := math.Round(percent*10000) / 10000
	s.emitLocked(StreamEvent{Event: EventAssetProgress, Index: index, Num: t.num, Percent: rounded})
}

func (s *streamProgress) Score(index string, score string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	t := s.taskLocked(index, nil)
	t.score = score
	s.emitLocked(StreamEvent{Event: EventAssetScore, Index: index, Num: t.num, Score: score})
}

func (s *streamProgress) Errored(index string) { s.finish(index, StateErrored) }

func (s *streamProgress) NotApplicable(index string) { s.finish(index, StateNotApplicable) }

func (s *streamProgress) Completed(index string) { s.finish(index, StateCompleted) }

func (s *streamProgress) finish(index string, state string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	t := s.taskLocked(index, nil)
	if t.done {
		return
	}
	t.done = true

	switch state {
	case StateErrored:
		s.errored++
	case StateNotApplicable:
		s.notApplicable++
	default:
		s.completed++
	}

	e := StreamEvent{
		Event: EventAssetDone,
		Index: index,
		Num:   t.num,
		Score: t.score,
		State: state,
		Done:  s.completed + s.errored + s.notApplicable,
		Total: len(s.order),
	}
	if !t.startedAt.IsZero() {
		e.DurationMs = s.now().Sub(t.startedAt).Milliseconds()
	}
	s.emitLocked(e)
}

// Close writes the summary event and releases the destination. It is
// idempotent because the scanner calls it explicitly and from a defer.
func (s *streamProgress) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return
	}

	s.emitLocked(StreamEvent{
		Event:         EventScanDone,
		Total:         len(s.order),
		Done:          s.completed + s.errored + s.notApplicable,
		Completed:     s.completed,
		Errored:       s.errored,
		NotApplicable: s.notApplicable,
		Discovered:    s.discovered,
		Filtered:      s.filtered,
		DurationMs:    s.now().Sub(s.startedAt).Milliseconds(),
	})

	s.closed = true
	if s.closer != nil {
		if err := s.closer.Close(); err != nil {
			log.Warn().Err(err).Msg("failed to close progress stream")
		}
	}
}
