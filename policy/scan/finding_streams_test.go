// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/go-hclog"
	goplugin "github.com/hashicorp/go-plugin"
	"github.com/hashicorp/go-plugin/runner"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/datalakes/inmemory"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/findingexchange"
	"go.mondoo.com/cnspec/policy/scandb"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
	"google.golang.org/grpc/status"
)

// The end-to-end tests run a provider in a subprocess over go-plugin, the way
// the coordinator runs every installed provider: the test binary re-executes
// itself as the plugin (the pattern of mql's providers/findings_test.go). Its
// findings take the path a real provider's take: the SDK's FindingStream, the
// callback server the host's broker serves, the runtime's validation, the
// sink, the scan file.

// streamingPluginEnv marks a re-execution of the test binary that serves the
// streaming test provider instead of running tests.
const streamingPluginEnv = "CNSPEC_FINDINGS_PLUGIN_HELPER"

func TestMain(m *testing.M) {
	if os.Getenv(streamingPluginEnv) == "1" {
		goplugin.Serve(&goplugin.ServeConfig{
			HandshakeConfig: plugin.Handshake,
			Plugins:         map[string]goplugin.Plugin{"provider": &plugin.ProviderPluginImpl{Impl: newStreamingTestProvider()}},
			GRPCServer:      goplugin.DefaultGRPCServer,
			Logger:          hclog.NewNullLogger(),
		})
		os.Exit(0)
	}
	code := m.Run()
	goplugin.CleanupClients()
	os.Exit(code)
}

// streamingTestProvider is a provider whose only resource streams findings.
// GetData runs one stream as its arguments say and answers with what the
// provider saw, as JSON.
type streamingTestProvider struct {
	*plugin.Service
	mu       sync.Mutex
	runtimes map[uint32]*plugin.Runtime
	lastID   uint32
}

func newStreamingTestProvider() *streamingTestProvider {
	return &streamingTestProvider{Service: plugin.NewService(), runtimes: map[uint32]*plugin.Runtime{}}
}

func (p *streamingTestProvider) ParseCLI(*plugin.ParseCLIReq) (*plugin.ParseCLIRes, error) {
	return &plugin.ParseCLIRes{}, nil
}

func (p *streamingTestProvider) Connect(req *plugin.ConnectReq, cb plugin.ProviderCallback) (*plugin.ConnectRes, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastID++
	p.runtimes[p.lastID] = &plugin.Runtime{Callback: cb}
	return &plugin.ConnectRes{Id: p.lastID, Name: "streaming", Asset: req.Asset}, nil
}

func (p *streamingTestProvider) MockConnect(req *plugin.ConnectReq, cb plugin.ProviderCallback) (*plugin.ConnectRes, error) {
	return p.Connect(req, cb)
}

// streamOutcome is what the provider saw while streaming.
type streamOutcome struct {
	Unsupported bool
	OpenErr     string
	EmitErr     string
	CloseErr    string
	Counts      plugin.FindingStreamCounts
}

func (p *streamingTestProvider) GetData(req *plugin.DataReq) (*plugin.DataRes, error) {
	p.mu.Lock()
	rt := p.runtimes[req.Connection]
	p.mu.Unlock()
	if rt == nil {
		return nil, errors.New("unknown connection")
	}
	args := plugin.PrimitiveArgsToRawDataArgs(req.Args, rt)
	source, _ := args["source"].Value.(string)
	mode, _ := args["mode"].Value.(string)
	count, _ := args["count"].Value.(int64)

	var out streamOutcome
	s, err := rt.OpenFindings(source, "/scan")
	switch {
	case errors.Is(err, plugin.ErrFindingsUnsupported):
		out.Unsupported = true
	case err != nil:
		out.OpenErr = status.Code(err).String() + ": " + err.Error()
	default:
		for i := range int(count) {
			if err := s.Emit(streamedTestFinding(source, i)); err != nil && out.EmitErr == "" {
				out.EmitErr = err.Error()
			}
		}
		if mode == "bad" {
			// The runtime rejects a document without a ref; the sink drops a
			// category finding.exchange has no name for.
			noRef := streamedTestFinding(source, -1)
			noRef.GetFex().Ref = ""
			oddCategory := streamedTestFinding(source, -2)
			oddCategory.GetFex().Details.Category = 99
			_ = s.Emit(noRef)
			_ = s.Emit(oddCategory)
		}
		if mode == "noclose" {
			_ = s.Flush()
		} else if err := s.Close(true, ""); err != nil {
			out.CloseErr = err.Error()
		}
		out.Counts = s.Counts()
	}

	raw, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return &plugin.DataRes{Data: llx.StringPrimitive(string(raw))}, nil
}

// streamedTestFinding builds the document a YARA-like provider would stream
// for match i, with the id and vocabulary of finding.exchange. Synthetic: no
// streaming provider has shipped.
func streamedTestFinding(source string, i int) *fex.FindingDocument {
	ref := "rule_" + strconv.Itoa(i%50)
	path := "/scan/dir_" + strconv.Itoa(i/1000) + "/file_" + strconv.Itoa(i)
	severity, _ := fex.NormalizeFindingSeverity("high")
	return fex.FexToDocument(&fex.FindingExchange{
		Id:      fex.DeriveFindingID(ref, path, ""),
		Ref:     ref,
		Mrn:     "//assets.example/attacker-chosen",
		Summary: ref,
		Source:  &fex.Source{Name: source},
		Details: &fex.FindingDetail{
			Category:    fex.FindingCategoryValue("malware"),
			Severity:    &fex.Severity{Rating: fex.SeverityRatingValue(severity)},
			Description: "matched rule " + ref,
		},
		Evidences: []*fex.Evidence{{Details: &fex.Evidence_File{File: &fex.File{Path: path, Contents: "matched bytes"}}}},
	})
}

var (
	streamingPluginOnce sync.Once
	streamingPlugin     plugin.ProviderPlugin
	streamingPluginErr  error
)

// startStreamingPlugin starts the test provider in a subprocess, once per
// test binary.
func startStreamingPlugin(t testing.TB) plugin.ProviderPlugin {
	t.Helper()
	streamingPluginOnce.Do(func() {
		exe, err := os.Executable()
		if err != nil {
			streamingPluginErr = err
			return
		}
		client := goplugin.NewClient(&goplugin.ClientConfig{
			HandshakeConfig:  plugin.Handshake,
			Plugins:          plugin.PluginMap,
			AllowedProtocols: []goplugin.Protocol{goplugin.ProtocolGRPC},
			Logger:           hclog.NewNullLogger(),
			StartTimeout:     30 * time.Second,
			Managed:          true,
			// go-plugin hands its runner a command that carries only the
			// environment the server needs; the runner runs this binary.
			RunnerFunc: func(_ hclog.Logger, spec *exec.Cmd, _ string) (runner.Runner, error) {
				cmd := exec.Command(exe)
				cmd.Env = append(spec.Env, streamingPluginEnv+"=1")
				return &helperRunner{cmd: cmd}, nil
			},
		})
		rpc, err := client.Client()
		if err != nil {
			client.Kill()
			streamingPluginErr = err
			return
		}
		raw, err := rpc.Dispense("provider")
		if err != nil {
			client.Kill()
			streamingPluginErr = err
			return
		}
		streamingPlugin = raw.(plugin.ProviderPlugin)
	})
	require.NoError(t, streamingPluginErr)
	return streamingPlugin
}

// capturingPlugin records the id of the connection the runtime makes.
type capturingPlugin struct {
	plugin.ProviderPlugin
	id uint32
}

func (c *capturingPlugin) Connect(req *plugin.ConnectReq, cb plugin.ProviderCallback) (*plugin.ConnectRes, error) {
	res, err := c.ProviderPlugin.Connect(req, cb)
	if err == nil {
		c.id = res.Id
	}
	return res, err
}

// helperRunner runs the plugin subprocess like go-plugin's own runner, but
// drops what the test binary prints on stdout before the handshake: mql's
// testutils, which other tests of this package import, print the active
// features from an init function, and go-plugin reads the first line of
// stdout as the handshake.
type helperRunner struct {
	cmd    *exec.Cmd
	stdout io.ReadCloser
	stderr io.ReadCloser
}

func (r *helperRunner) Start(context.Context) error {
	out, err := r.cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if r.stderr, err = r.cmd.StderrPipe(); err != nil {
		return err
	}
	if err := r.cmd.Start(); err != nil {
		return err
	}
	pr, pw := io.Pipe()
	r.stdout = pr
	go func() {
		scanner := bufio.NewScanner(out)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "--->") {
				continue
			}
			if _, err := io.WriteString(pw, line+"\n"); err != nil {
				break
			}
		}
		_ = pw.CloseWithError(scanner.Err())
	}()
	return nil
}

func (r *helperRunner) Diagnose(context.Context) string { return "" }
func (r *helperRunner) Stdout() io.ReadCloser           { return r.stdout }
func (r *helperRunner) Stderr() io.ReadCloser           { return r.stderr }
func (r *helperRunner) Name() string                    { return r.cmd.Path }
func (r *helperRunner) Wait(context.Context) error      { return r.cmd.Wait() }
func (r *helperRunner) Kill(context.Context) error {
	if r.cmd.Process == nil {
		return nil
	}
	return r.cmd.Process.Kill()
}
func (r *helperRunner) ID() string {
	if r.cmd.Process == nil {
		return ""
	}
	return strconv.Itoa(r.cmd.Process.Pid)
}
func (r *helperRunner) PluginToHost(n, a string) (string, string, error) {
	return n, a, nil
}
func (r *helperRunner) HostToPlugin(n, a string) (string, string, error) {
	return n, a, nil
}

// connectStreaming connects the plugin to runtime as a provider that
// declares the yara source, and returns the connection id.
func connectStreaming(t testing.TB, runtime *providers.Runtime, plug plugin.ProviderPlugin) uint32 {
	t.Helper()
	conf := plugin.Provider{Name: "yara-test", ID: "go.mondoo.com/cnspec/test/yara-test", FindingSources: []string{"yara"}}
	capture := &capturingPlugin{ProviderPlugin: plug}
	require.NoError(t, runtime.UseInProcessProvider(conf, &resources.Schema{}, capture, nil))
	return capture.id
}

func runStream(t testing.TB, plug plugin.ProviderPlugin, conn uint32, count int, mode string) streamOutcome {
	t.Helper()
	res, err := plug.GetData(&plugin.DataReq{
		Connection: conn,
		Resource:   "stream",
		Args: map[string]*llx.Primitive{
			"source": llx.StringPrimitive("yara"),
			"count":  llx.IntPrimitive(int64(count)),
			"mode":   llx.StringPrimitive(mode),
		},
	})
	require.NoError(t, err)
	var out streamOutcome
	require.NoError(t, json.Unmarshal(res.Data.Value, &out))
	return out
}

// scanFile is one asset's scan file, written through the datalake the scan
// uses (inmemory over the scandb wrapper).
type scanFile struct {
	store *scandb.SqliteScanDataStore
	db    *inmemory.Db
	mrn   string
}

func newScanFile(t testing.TB, runtime llx.Runtime) *scanFile {
	t.Helper()
	const mrn = "//assets.test/asset1"
	store, err := scandb.NewSqliteScanDataStore(filepath.Join(t.TempDir(), "scan.db"), mrn, scandb.WithWriteTimeChecksums())
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	db, _, err := inmemory.NewServices(runtime, inmemory.WithDataWriter(scandb.NewScanDataStoreWrapper(store, mrn)))
	require.NoError(t, err)
	return &scanFile{store: store, db: db, mrn: mrn}
}

func (f *scanFile) findings(t testing.TB) map[string]*fex.FindingExchange {
	t.Helper()
	res := map[string]*fex.FindingExchange{}
	require.NoError(t, f.store.StreamFindings(context.Background(), func(doc *fex.FindingDocument) error {
		res[doc.GetFex().GetSource().GetName()+"/"+doc.GetFex().GetId()] = doc.GetFex()
		return nil
	}))
	return res
}

func (f *scanFile) sources(t testing.TB) []policy.FindingSource {
	t.Helper()
	res, err := f.store.GetFindingSources(context.Background())
	require.NoError(t, err)
	return res
}

func uploadResultsV2(ctx context.Context) context.Context {
	return mql.WithFeature(ctx, mql.UploadResultsV2)
}

func TestFindingStreams_EndToEnd(t *testing.T) {
	plug := startStreamingPlugin(t)
	ctx := uploadResultsV2(context.Background())

	t.Run("many batches arrive complete, beside concurrent scan writes", func(t *testing.T) {
		runtime := providers.Coordinator.NewRuntime()
		sink := installFindingsSink(ctx, runtime)
		require.NotNil(t, sink)
		conn := connectStreaming(t, runtime, plug)
		file := newScanFile(t, runtime)
		sink.bind(file.db, file.mrn)

		// The executor writes the asset's results while the provider streams.
		stop := make(chan struct{})
		var wrote atomic.Int64
		var writeErr error
		var wg sync.WaitGroup
		wg.Go(func() {
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				if err := file.store.WriteData(ctx, []*llx.Result{{CodeId: "c" + strconv.Itoa(i), Data: llx.StringPrimitive("x")}}); err != nil {
					writeErr = err
					return
				}
				wrote.Add(1)
			}
		})
		out := runStream(t, plug, conn, 3000, "complete")
		close(stop)
		wg.Wait()
		require.NoError(t, writeErr)

		assert.Equal(t, streamOutcome{Counts: plugin.FindingStreamCounts{Emitted: 3000, Accepted: 3000}}, out)
		require.NoError(t, sink.finish(ctx, runtime, nil))

		got := file.findings(t)
		require.Len(t, got, 3000)
		first := got["yara/"+fex.DeriveFindingID("rule_0", "/scan/dir_0/file_0", "")]
		require.NotNil(t, first)
		assert.Empty(t, first.Mrn)
		assert.Equal(t, "rule_0", first.GroupId, "normalized like a finding.exchange")
		assert.Equal(t, fex.SeverityRating_SEVERITY_RATING_HIGH, first.Details.Severity.Rating)
		assert.Equal(t, &fex.File{Path: "/scan/dir_0/file_0"}, first.Evidences[0].GetFile(), "contents are not stored")
		assert.Equal(t, []policy.FindingSource{{Source: "yara", Complete: true}}, file.sources(t))

		var rows int64
		require.NoError(t, file.store.StreamData(ctx, func(string, *llx.Result) error { rows++; return nil }))
		assert.Equal(t, wrote.Load(), rows, "no data row was lost")
		assert.Positive(t, rows, "the writes did overlap the stream")
	})

	t.Run("a provider connected before the sink streams into it", func(t *testing.T) {
		// This is how the asset's main provider is connected: the explorer
		// connects it before scanSingleAsset installs the sink.
		runtime := providers.Coordinator.NewRuntime()
		conn := connectStreaming(t, runtime, plug)
		sink := installFindingsSink(ctx, runtime)
		require.NotNil(t, sink)
		file := newScanFile(t, runtime)
		sink.bind(file.db, file.mrn)

		out := runStream(t, plug, conn, 300, "complete")
		assert.Equal(t, streamOutcome{Counts: plugin.FindingStreamCounts{Emitted: 300, Accepted: 300}}, out)
		require.NoError(t, sink.finish(ctx, runtime, nil))
		assert.Len(t, file.findings(t), 300)
		assert.Equal(t, []policy.FindingSource{{Source: "yara", Complete: true}}, file.sources(t))
	})

	t.Run("a scan without a sink refuses the stream and records nothing", func(t *testing.T) {
		runtime := providers.Coordinator.NewRuntime()
		conn := connectStreaming(t, runtime, plug)
		require.Nil(t, installFindingsSink(context.Background(), runtime), "no scan file, no sink")

		out := runStream(t, plug, conn, 10, "complete")
		assert.Equal(t, streamOutcome{Unsupported: true}, out)
		assert.Empty(t, runtime.FinishFindings(), "a source that never streamed is absent: not observed")
	})

	t.Run("a cancelled scan keeps what arrived and records the source incomplete", func(t *testing.T) {
		runtime := providers.Coordinator.NewRuntime()
		sink := installFindingsSink(ctx, runtime)
		conn := connectStreaming(t, runtime, plug)
		file := newScanFile(t, runtime)
		sink.bind(file.db, file.mrn)

		scanCtx, cancel := context.WithCancel(ctx)
		out := runStream(t, plug, conn, 600, "noclose")
		assert.Equal(t, uint64(600), out.Counts.Accepted)
		cancel()
		require.NoError(t, sink.finish(context.WithoutCancel(scanCtx), runtime, scanCtx.Err()))

		assert.Len(t, file.findings(t), 600)
		assert.Equal(t, []policy.FindingSource{{Source: "yara", Complete: false}}, file.sources(t))

		// Unbound: a batch that arrives after the scan is refused, and the
		// runtime's books start over.
		out = runStream(t, plug, conn, 1, "complete")
		assert.Contains(t, out.EmitErr+out.CloseErr, errNoScanFile.Error())
		assert.Len(t, file.findings(t), 600)
	})

	t.Run("bad documents make the source incomplete", func(t *testing.T) {
		runtime := providers.Coordinator.NewRuntime()
		sink := installFindingsSink(ctx, runtime)
		conn := connectStreaming(t, runtime, plug)
		file := newScanFile(t, runtime)
		sink.bind(file.db, file.mrn)

		out := runStream(t, plug, conn, 5, "bad")
		assert.Equal(t, plugin.FindingStreamCounts{Emitted: 7, Accepted: 6, Rejected: 1}, out.Counts,
			"the runtime rejects the document without ref; the sink takes the odd category and drops it")
		require.NoError(t, sink.finish(ctx, runtime, nil))
		assert.Len(t, file.findings(t), 5)
		assert.Equal(t, []policy.FindingSource{{Source: "yara", Complete: false}}, file.sources(t))
	})

	t.Run("the two routes merge: completeness by AND, the first finding wins", func(t *testing.T) {
		runtime := providers.Coordinator.NewRuntime()
		sink := installFindingsSink(ctx, runtime)
		conn := connectStreaming(t, runtime, plug)
		file := newScanFile(t, runtime)
		sink.bind(file.db, file.mrn)

		// The finding.exchange route wrote first: one finding with the id
		// the stream will also send, and an incomplete verdict for yara.
		id := fex.DeriveFindingID("rule_0", "/scan/dir_0/file_0", "")
		f, err := findingexchange.Convert(findingexchange.Values{ID: id, Source: "yara", Ref: "rule_0", Summary: "from a query"})
		require.NoError(t, err)
		require.NoError(t, file.db.WriteFindings(ctx, file.mrn, []*fex.FindingDocument{findingexchange.Document(f)}))
		require.NoError(t, file.db.WriteFindingSources(ctx, file.mrn, []policy.FindingSource{{Source: "yara", Complete: false}}))

		runStream(t, plug, conn, 3, "complete")
		require.NoError(t, sink.finish(ctx, runtime, nil))

		got := file.findings(t)
		assert.Len(t, got, 3)
		assert.Equal(t, "from a query", got["yara/"+id].Summary, "INSERT OR IGNORE: the first write of an id wins")
		assert.Equal(t, []policy.FindingSource{{Source: "yara", Complete: false}}, file.sources(t),
			"a complete stream does not hide the query route's incomplete verdict")
	})
}

// fakeFindingsRuntime stands in for the runtime's verdicts.
type fakeFindingsRuntime struct {
	sink     providers.FindingsSink
	verdicts []providers.FindingSourceVerdict
}

func (f *fakeFindingsRuntime) SetFindingsSink(sink providers.FindingsSink) { f.sink = sink }
func (f *fakeFindingsRuntime) FinishFindings() []providers.FindingSourceVerdict {
	v := f.verdicts
	f.verdicts = nil
	return v
}

// notKeepingStore keeps no findings, like the datalake of a scan without a
// scan file.
type notKeepingStore struct{ fakeFindingsStore }

func (*notKeepingStore) KeepsFindings(string) bool { return false }

func TestInstallFindingsSink(t *testing.T) {
	rt := &fakeFindingsRuntime{}
	assert.Nil(t, installFindingsSink(context.Background(), rt), "no scan file, no sink")
	assert.Nil(t, rt.sink)

	sink := installFindingsSink(uploadResultsV2(context.Background()), rt)
	require.NotNil(t, sink)
	assert.Same(t, sink, rt.sink)
}

func TestStreamedFindings_WriteFindings(t *testing.T) {
	ctx := context.Background()

	t.Run("unbound refuses", func(t *testing.T) {
		s := &streamedFindings{}
		assert.ErrorIs(t, s.WriteFindings(ctx, "yara", []*fex.FindingDocument{streamedTestFinding("yara", 1)}), errNoScanFile)
	})

	t.Run("a store that keeps no findings leaves it unbound", func(t *testing.T) {
		s := &streamedFindings{}
		s.bind(&notKeepingStore{}, "a")
		assert.ErrorIs(t, s.WriteFindings(ctx, "yara", []*fex.FindingDocument{streamedTestFinding("yara", 1)}), errNoScanFile)
	})

	t.Run("normalizes, drops what cannot be stored", func(t *testing.T) {
		store := &fakeFindingsStore{}
		s := &streamedFindings{}
		s.bind(store, "a")
		vex := fex.VexToDocument(&fex.VulnerabilityExchange{Id: "CVE-2026-1", Source: &fex.Source{Name: "yara"}})
		other := streamedTestFinding("clamav", 2)
		require.NoError(t, s.WriteFindings(ctx, "yara", []*fex.FindingDocument{streamedTestFinding("yara", 1), vex, other}))
		require.Len(t, store.batches, 1)
		require.Len(t, store.batches[0], 1)
		assert.Equal(t, "rule_1", store.batches[0][0].GetFex().GroupId)
		assert.Empty(t, store.batches[0][0].GetFex().Mrn)
		require.Contains(t, s.dropped, "yara")
		assert.Equal(t, uint64(2), s.dropped["yara"].count)

		// A batch with nothing to store writes nothing.
		require.NoError(t, s.WriteFindings(ctx, "yara", []*fex.FindingDocument{vex}))
		assert.Len(t, store.batches, 1)
	})

	t.Run("a store error fails the batch", func(t *testing.T) {
		s := &streamedFindings{}
		s.bind(&fakeFindingsStore{failAt: 1}, "a")
		assert.Error(t, s.WriteFindings(ctx, "yara", []*fex.FindingDocument{streamedTestFinding("yara", 1)}))
	})

	t.Run("dropped reasons are bounded", func(t *testing.T) {
		s := &streamedFindings{}
		s.bind(&fakeFindingsStore{}, "a")
		for range 10 {
			require.NoError(t, s.WriteFindings(ctx, "yara", []*fex.FindingDocument{{}}))
		}
		assert.Equal(t, uint64(10), s.dropped["yara"].count)
		assert.Len(t, s.dropped["yara"].reasons, maxDroppedReasons)
	})
}

func TestStreamedFindings_Finish(t *testing.T) {
	ctx := context.Background()
	verdicts := func() []providers.FindingSourceVerdict {
		return []providers.FindingSourceVerdict{
			{Source: "clamav", Complete: false, Streams: 1, Reasons: []string{"stream 2 closed incomplete"}},
			{Source: "yara", Complete: true, Streams: 2, Accepted: 10},
		}
	}

	for name, tc := range map[string]struct {
		scanErr  error
		drop     bool
		wantYara bool
	}{
		"complete":        {wantYara: true},
		"dropped finding": {drop: true},
		"scan failed":     {scanErr: errors.New("cancelled")},
	} {
		t.Run(name, func(t *testing.T) {
			store := &fakeFindingsStore{}
			s := &streamedFindings{}
			s.bind(store, "a")
			if tc.drop {
				require.NoError(t, s.WriteFindings(ctx, "yara", []*fex.FindingDocument{{}}))
			}
			require.NoError(t, s.finish(ctx, &fakeFindingsRuntime{verdicts: verdicts()}, tc.scanErr))
			assert.Equal(t, []policy.FindingSource{
				{Source: "clamav", Complete: false},
				{Source: "yara", Complete: tc.wantYara},
			}, store.sources)

			assert.ErrorIs(t, s.WriteFindings(ctx, "yara", []*fex.FindingDocument{streamedTestFinding("yara", 1)}), errNoScanFile,
				"finish unbinds the sink")
		})
	}

	t.Run("no verdicts, nothing written", func(t *testing.T) {
		store := &fakeFindingsStore{}
		s := &streamedFindings{}
		s.bind(store, "a")
		require.NoError(t, s.finish(ctx, &fakeFindingsRuntime{}, nil))
		assert.Nil(t, store.sources)
	})

	t.Run("never bound: the verdicts are taken, nothing written", func(t *testing.T) {
		rt := &fakeFindingsRuntime{verdicts: verdicts()}
		require.NoError(t, (&streamedFindings{}).finish(ctx, rt, nil))
		assert.Nil(t, rt.verdicts, "the runtime's books are reset for the next scan")
	})

	t.Run("nil sink", func(t *testing.T) {
		var s *streamedFindings
		require.NoError(t, s.finish(ctx, &fakeFindingsRuntime{}, nil))
	})
}

// BenchmarkStreamedFindingsIntoScanFile streams 100,000 findings per
// operation from the subprocess provider through the whole host path. In
// "scanfile" they are written into a scan file with write-time checksums; in
// "discard" the sink normalizes them and a store discards them, which
// separates the cost of the file from the cost of the transport. It reports
// the rate; the peak Go heap and the peak memory the Go runtime holds from
// the OS (Sys less HeapReleased), both sampled every 10 ms while streaming;
// the heap retained after the stream; and this process's resident set before
// the stream, at its peak by the end of the stream, and at its peak after
// the scan file's Finalize (VmRSS, VmHWM; Linux only). The provider runs in
// its own process and is not counted.
//
//	go test ./policy/scan/ -run '^$' -bench StreamedFindingsIntoScanFile -benchtime 1x
func BenchmarkStreamedFindingsIntoScanFile(b *testing.B) {
	for _, target := range []string{"scanfile", "discard"} {
		b.Run(target, func(b *testing.B) { benchmarkStreamedFindings(b, target) })
	}
}

// discardingStore keeps findings and throws them away.
type discardingStore struct{}

func (discardingStore) KeepsFindings(string) bool { return true }
func (discardingStore) WriteFindings(context.Context, string, []*fex.FindingDocument) error {
	return nil
}
func (discardingStore) WriteFindingSources(context.Context, string, []policy.FindingSource) error {
	return nil
}

func benchmarkStreamedFindings(b *testing.B, target string) {
	const n = 100_000
	plug := startStreamingPlugin(b)
	ctx := uploadResultsV2(context.Background())

	for b.Loop() {
		b.StopTimer()
		goruntime.GC()
		var before goruntime.MemStats
		goruntime.ReadMemStats(&before)
		rssBefore := procStatus("VmRSS:")
		runtime := providers.Coordinator.NewRuntime()
		sink := installFindingsSink(ctx, runtime)
		conn := connectStreaming(b, runtime, plug)
		var file *scanFile
		if target == "scanfile" {
			file = newScanFile(b, runtime)
			sink.bind(file.db, file.mrn)
		} else {
			sink.bind(discardingStore{}, "a")
		}

		var peak, peakSys atomic.Uint64
		stop := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			var m goruntime.MemStats
			ticker := time.NewTicker(10 * time.Millisecond)
			defer ticker.Stop()
			for {
				goruntime.ReadMemStats(&m)
				if m.HeapAlloc > peak.Load() {
					peak.Store(m.HeapAlloc)
				}
				if m.Sys-m.HeapReleased > peakSys.Load() {
					peakSys.Store(m.Sys - m.HeapReleased)
				}
				select {
				case <-stop:
					return
				case <-ticker.C:
				}
			}
		})

		b.StartTimer()
		start := time.Now()
		out := runStream(b, plug, conn, n, "complete")
		require.NoError(b, sink.finish(ctx, runtime, nil))
		elapsed := time.Since(start)
		b.StopTimer()

		close(stop)
		wg.Wait()
		require.Equal(b, uint64(n), out.Counts.Accepted)
		// Before Finalize: its VACUUM rebuilds the file in memory
		// (temp_store=MEMORY), which is a cost of every scan file, not of
		// streaming.
		hwmStream := procStatus("VmHWM:")

		var after goruntime.MemStats
		goruntime.GC()
		goruntime.ReadMemStats(&after)
		if file != nil {
			require.Equal(b, []policy.FindingSource{{Source: "yara", Complete: true}}, file.sources(b))
			path, err := file.store.Finalize()
			require.NoError(b, err)
			info, err := os.Stat(path)
			require.NoError(b, err)
			b.ReportMetric(float64(info.Size())/(1<<20), "file-MiB")
		}

		b.ReportMetric(float64(n)/elapsed.Seconds(), "findings/s")
		b.ReportMetric(float64(elapsed.Microseconds())/float64(n), "µs/finding")
		b.ReportMetric(float64(peak.Load())/(1<<20), "peak-heap-MiB")
		b.ReportMetric(float64(peakSys.Load())/(1<<20), "peak-gosys-MiB")
		b.ReportMetric(float64(int64(peak.Load())-int64(before.HeapAlloc))/(1<<20), "peak-heap-delta-MiB")
		b.ReportMetric(float64(int64(after.HeapAlloc)-int64(before.HeapAlloc))/(1<<20), "retained-heap-MiB")
		if rssBefore > 0 {
			b.ReportMetric(float64(rssBefore)/(1<<20), "VmRSS-before-MiB")
			b.ReportMetric(float64(hwmStream)/(1<<20), "VmHWM-stream-MiB")
			b.ReportMetric(float64(procStatus("VmHWM:"))/(1<<20), "VmHWM-finalize-MiB")
		}
		b.StartTimer()
	}
}

// procStatus reads a size in kB from /proc/self/status, in bytes, or 0.
func procStatus(key string) int64 {
	raw, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		if rest, ok := strings.CutPrefix(line, key); ok {
			var kb int64
			if _, err := fmt.Sscanf(strings.TrimSpace(rest), "%d kB", &kb); err == nil {
				return kb << 10
			}
		}
	}
	return 0
}
