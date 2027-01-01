// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/internal/bundle"
	"go.mondoo.com/cnspec/internal/checkdraft"
	"go.mondoo.com/cnspec/internal/reportfixture"
	"go.mondoo.com/cnspec/internal/requirements"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
)

// TestRecordTranscripts runs the installed Claude Code, Codex and pi through
// their adapters with tiny prompts and writes what the CLIs emit, scrubbed,
// to the adapters' testdata (acp/adapter/testdata). It uses the agents' own
// logins, so it only runs on request:
//
//	go build -o /tmp/cnspec ./apps/cnspec
//	CNSPEC_ACP_RECORD=1 CNSPEC_BIN=/tmp/cnspec go test ./cli/launcher/agent -run TestRecordTranscripts
func TestRecordTranscripts(t *testing.T) {
	if os.Getenv("CNSPEC_ACP_RECORD") == "" {
		t.Skip("set CNSPEC_ACP_RECORD=1 and CNSPEC_BIN to record transcripts of the installed agents")
	}
	bin := os.Getenv("CNSPEC_BIN")
	require.NotEmpty(t, bin, "CNSPEC_BIN is the cnspec binary that runs the MCP bridge")
	home, _ := os.UserHomeDir()

	for _, f := range Detect(os.Getenv("PATH"), home) {
		if f.Adapter == "" || os.Getenv("CNSPEC_ACP_AGENT") != "" && f.ID != os.Getenv("CNSPEC_ACP_AGENT") {
			continue
		}
		t.Run(f.ID, func(t *testing.T) {
			record := func(name, prompt string, cancelAfter bool) {
				var raw bytes.Buffer
				host := &fakeHost{report: mustReport(t)}
				ln, err := Listen(context.Background(), &MCPServer{Name: "cnspec", Version: "test", Tools: Tools(forms.Catalog(forms.Embedded()), host)})
				require.NoError(t, err)
				defer ln.Close()
				dir := ln.Dir()
				adapterTrace = &raw
				defer func() { adapterTrace = nil }()
				s, err := Start(context.Background(), Open, f, dir, ln.Server(bin))
				require.NoError(t, err)
				defer s.Close()
				s.started = true // no instructions: keep the prompt tiny
				s.Prompt(prompt)
				deadline := time.After(6 * time.Minute) // a small local model is slow
				cancelled := false
				for {
					select {
					case ev := <-s.Events():
						switch e := ev.(type) {
						case UpdateEvent:
							if cancelAfter && !cancelled && e.Update.AgentMessageChunk != nil {
								cancelled = true
								s.Cancel()
							}
						case TurnDoneEvent:
							t.Logf("%s: stop %s, err %v", name, e.Stop, e.Err)
							writeFixture(t, f.ID+"-"+name+".jsonl", raw.Bytes(), home, dir)
							return
						}
					case <-deadline:
						t.Fatal("no end of turn")
					}
				}
			}
			record("text", "Reply with the word ok and nothing else.", false)
			record("tool", "Call the search tool with the query kubernetes, then reply with the word ok.", false)
			record("cancel", "Count from 1 to 300, one number per line, nothing else.", true)
		})
	}
}

type fakeHost struct {
	proposals []Proposal
	report    *policy.ReportCollection
	closed    []string
	closeErr  error
	scanning  bool
	views     []View
	showErr   error
	queries   []string
	queryErr  error
	drafts    []checkdraft.Draft
	draftRun  DraftRun
	saves     []string
	questions []Question
	reads     []FileRef
	dropped   []string
	shipped   []bundle.CopiedCheck
	list      requirements.List
	scans     []Scan
	policies  []PolicyRef
	bundles   map[string]*policy.Bundle
	schema    resources.ResourcesSchema
	platform  PlatformChecks
	searchErr error
	searched  []string
}

func (h *fakeHost) SearchChecks(_ context.Context, words string) (PlatformChecks, error) {
	h.searched = append(h.searched, words)
	return h.platform, h.searchErr
}

func (h *fakeHost) FoundChecks() []FoundCheck { return h.platform.Checks }

func (h *fakeHost) Policies(context.Context) ([]PolicyRef, error) {
	if h.policies == nil {
		return nil, errors.New("cnspec could not reach the policy registry")
	}
	return h.policies, nil
}

func (h *fakeHost) PolicyBundle(_ context.Context, p PolicyRef) (*policy.Bundle, error) {
	if b := h.bundles[p.UID]; b != nil {
		return b, nil
	}
	return nil, errors.New("no bundle")
}

func (h *fakeHost) Frameworks(context.Context) ([]FrameworkRef, error) {
	return nil, errors.New("frameworks come from Mondoo Platform: the user signs in with /login")
}

func (h *fakeHost) Providers() []ProviderRef {
	return []ProviderRef{{Name: "os", Version: "13.1.0", Connectors: []string{"local", "ssh"}}, {Name: "k8s", Version: "13.0.2", Connectors: []string{"k8s"}}}
}

func (h *fakeHost) Schema() resources.ResourcesSchema { return h.schema }

func (h *fakeHost) About() About {
	return About{Version: "13.0.0", Providers: h.Providers()}
}

func (h *fakeHost) Scans() []Scan { return h.scans }

func (h *fakeHost) Scanning() bool { return h.scanning }
func (h *fakeHost) Query(_ context.Context, mql, asset, _ string) (string, error) {
	h.queries = append(h.queries, mql)
	if h.queryErr != nil {
		return "", h.queryErr
	}
	return `["ok"]`, nil
}
func (h *fakeHost) Draft(_ context.Context, d checkdraft.Draft) (DraftRun, error) {
	if h.queryErr != nil {
		return DraftRun{}, h.queryErr
	}
	h.drafts = append(h.drafts, d)
	return h.draftRun, nil
}
func (h *fakeHost) SavePolicy(_ context.Context, r SaveRequest) error {
	if h.queryErr != nil {
		return h.queryErr
	}
	s := r.File + ": " + strings.Join(r.Titles, ", ")
	for _, c := range r.Copies {
		s += " + " + c.Policy + "/" + c.UID
	}
	h.saves = append(h.saves, s)
	return nil
}
func (h *fakeHost) DropDrafts(_ context.Context, titles []string) error {
	h.dropped = append(h.dropped, titles...)
	return h.queryErr
}
func (h *fakeHost) ShippedChecks(_ context.Context, checks []bundle.CopiedCheck) error {
	h.shipped = append(h.shipped, checks...)
	return h.queryErr
}
func (h *fakeHost) AllowRead(_ context.Context, f FileRef) error {
	h.reads = append(h.reads, f)
	return h.queryErr
}
func (h *fakeHost) Requirements() *requirements.List { return &h.list }
func (h *fakeHost) AskUser(_ context.Context, q Question) error {
	h.questions = append(h.questions, q)
	return h.queryErr
}
func (h *fakeHost) SaveCoverage(_ context.Context, file string) error {
	h.saves = append(h.saves, "coverage: "+file)
	return h.queryErr
}
func (h *fakeHost) Show(v View) error {
	if h.showErr != nil {
		return h.showErr
	}
	h.views = append(h.views, v)
	return nil
}

func (h *fakeHost) Close(reason string) error {
	if h.closeErr != nil {
		return h.closeErr
	}
	h.closed = append(h.closed, reason)
	return nil
}

func (h *fakeHost) Propose(p Proposal) error {
	h.proposals = append(h.proposals, p)
	return nil
}

func (h *fakeHost) Report() *policy.ReportCollection { return h.report }

func mustReport(t *testing.T) *policy.ReportCollection {
	c, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	return c
}

var (
	uuidRe = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	msgRe  = regexp.MustCompile(`(msg|toolu|call|rs|fc)_[A-Za-z0-9]{8,}`)
)

// keep reports whether a recorded line is one the adapters read; the rest
// (hooks, accounts, rate limits, the user's own MCP servers) is dropped.
func keep(line []byte) bool {
	var m struct{ Type, Method string }
	if json.Unmarshal(line, &m) != nil {
		return false
	}
	switch m.Type {
	case "stream_event", "assistant", "user", "result":
		return true
	case "message_update", "message_end", "tool_execution_start", "tool_execution_end", "agent_settled", "response", "extension_ui_request":
		return true // pi; not message_start, turn_end or agent_end, which repeat the system prompt
	}
	return strings.HasPrefix(m.Method, "item/") || strings.HasPrefix(m.Method, "turn/") || m.Method == "error"
}

func writeFixture(t *testing.T, name string, raw []byte, home, dir string) {
	var out bytes.Buffer
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	ids := map[string]string{}
	for sc.Scan() {
		line := sc.Bytes()
		if !keep(line) {
			continue
		}
		s := string(line)
		s = strings.ReplaceAll(s, WorkDir(dir), "/work")
		s = strings.ReplaceAll(s, dir, "/private")
		if home != "" {
			s = strings.ReplaceAll(s, home, "/home/user")
		}
		for _, re := range []*regexp.Regexp{uuidRe, msgRe} {
			s = re.ReplaceAllStringFunc(s, func(id string) string {
				if r, ok := ids[id]; ok {
					return r
				}
				r := fmt.Sprintf("id-%03d", len(ids)+1)
				ids[id] = r
				return r
			})
		}
		out.WriteString(scrubNumbers(s) + "\n")
	}
	testdata := filepath.Join("..", "..", "..", "acp", "adapter", "testdata")
	require.NoError(t, os.MkdirAll(testdata, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(testdata, name), out.Bytes(), 0o644))
}

// dropped are fields that change every run (usage, cost, timing) or say
// something about the account.
var dropped = map[string]bool{
	"usage": true, "modelUsage": true, "tokenUsage": true, "total_cost_usd": true, "duration_ms": true,
	"duration_api_ms": true, "rate_limit_info": true, "startedAt": true, "completedAt": true, "durationMs": true,
	"startedAtMs": true, "completedAtMs": true, "uuid": true, "api_message_id": true, "context_management": true,
	"container": true, "model": true, "permission_denials": true, "fast_mode_state": true,
	"emittedAtMs": true, "timestamp": true, "written_at": true, "ttft_ms": true,
}

// resultKeys are the fields of Claude Code's result line that are kept.
var resultKeys = map[string]bool{
	"type": true, "subtype": true, "is_error": true, "stop_reason": true, "result": true, "session_id": true, "errors": true,
}

// scrubNumbers drops the fields in dropped, at any depth.
func scrubNumbers(s string) string {
	var v any
	if json.Unmarshal([]byte(s), &v) != nil {
		return s
	}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, c := range x {
				if dropped[k] {
					delete(x, k)
					continue
				}
				walk(c)
			}
		case []any:
			for _, c := range x {
				walk(c)
			}
		}
	}
	walk(v)
	if m, ok := v.(map[string]any); ok && m["type"] == "result" {
		for k := range m {
			if !resultKeys[k] {
				delete(m, k)
			}
		}
	}
	b, _ := json.Marshal(v)
	return string(b)
}
