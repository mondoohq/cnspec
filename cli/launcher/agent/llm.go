// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Model servers: besides coding agents, `cnspec agent` talks to a model server
// directly, through its OpenAI-compatible chat API, with cnspec's tools
// (adapter_openai.go). Presets are servers on this machine, found by
// asking them; any other server is used only when the user names it:
//
//	CNSPEC_LLM_BASE_URL      the API base, e.g. https://llm.example.com/v1
//	CNSPEC_LLM_MODEL         the model to use there, or on a preset that has it
//	CNSPEC_LLM_API_KEY_ENV   the name of the variable that holds its key
//
// The key itself stays in that variable: cnspec reads it for each request
// and sends it only to the configured host.

// Environment variables of a model server the user names.
const (
	EnvLLMBaseURL = "CNSPEC_LLM_BASE_URL"
	EnvLLMModel   = "CNSPEC_LLM_MODEL"
	EnvLLMKeyEnv  = "CNSPEC_LLM_API_KEY_ENV"
)

const adapterOpenAI = "openai"

// LLM is a model server and the model to use on it.
type LLM struct {
	// BaseURL is the OpenAI-compatible API base, e.g.
	// http://127.0.0.1:11434/v1.
	BaseURL string
	// Model is the model in use; Models are those that can use tools.
	Model  string
	Models []LLMModel
	// KeyEnv names the variable with the API key: never the key.
	KeyEnv string
	// Remote is the host questions and results go to, when it is not this
	// machine.
	Remote string
	// Native talks Ollama's own chat API, which takes the context size.
	Native bool
	// preset is set for a server found at its default port, not named by the
	// user: no request goes to one that another user of this machine runs.
	preset bool
}

// LLMModel is a model the server has.
type LLMModel struct {
	Name    string
	Context int     // its context length in tokens; 0 when unknown
	Params  float64 // its size in billions of parameters; 0 when unknown
	// Modified is when it was pulled or changed; zero when unknown
	Modified time.Time
}

// model is the model in use, as the server listed it.
func (l *LLM) model() LLMModel {
	for _, m := range l.Models {
		if m.Name == l.Model {
			return m
		}
	}
	return LLMModel{Name: l.Model}
}

// SetModel picks a model the server has.
func (l *LLM) SetModel(name string) error {
	for _, m := range l.Models {
		if strings.EqualFold(m.Name, name) || strings.EqualFold(strings.TrimSuffix(m.Name, ":latest"), name) {
			l.Model = m.Name
			return nil
		}
	}
	var names []string
	for _, m := range l.Models {
		names = append(names, m.Name)
	}
	return fmt.Errorf("no model %q that can use tools; there are: %s", name, strings.Join(names, ", "))
}

// smallContext is the context below which cnspec's instructions and tools
// leave little room for the conversation.
const smallContext = 16384

// maxContext caps the context cnspec asks Ollama for: more costs memory.
const maxContext = 32768

// llmPreset is a model server on this machine at its default port.
type llmPreset struct {
	id, name, bin, base string
	native              bool
}

var llmPresets = []llmPreset{
	{"ollama", "Ollama", "ollama", "http://127.0.0.1:11434/v1", true},
	{"lmstudio", "LM Studio", "lms", "http://127.0.0.1:1234/v1", false},
	{"llamacpp", "llama.cpp", "llama-server", "http://127.0.0.1:8080/v1", false},
}

// LLMProbe is what DetectLLM found: the servers that answer, and what the
// user can do about the others.
type LLMProbe struct {
	Found []Found
	Hints []string
}

// probeTimeout bounds asking one server; servers on this machine answer at
// once or refuse.
var probeTimeout = 2 * time.Second

// DetectLLM asks the preset servers on this machine and the one in
// CNSPEC_LLM_BASE_URL which models they have. The one the user named comes
// first, so it is the default. getenv reads the
// environment and pathEnv is PATH; tests pass their own.
// IsAgentEnv tells whether variable k chooses or configures an agent or a
// model server for `cnspec agent`; tests clear them.
func IsAgentEnv(k string) bool {
	for _, p := range []string{"CNSPEC_LLM_", "CNSPEC_ACP_", "CNSPEC_UI_MCP_", "OPENAI_", "OLLAMA_"} {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	return false
}

func DetectLLM(ctx context.Context, getenv func(string) string, pathEnv string) LLMProbe {
	type result struct {
		found *Found
		hint  string
	}
	presets := slices.Clone(llmPresets)
	var hints []string
	if h := getenv("OLLAMA_HOST"); h != "" {
		base, ok := ollamaBase(h)
		if ok {
			presets[0].base = base
		} else {
			hints = append(hints, "OLLAMA_HOST points to another machine; cnspec uses a model server there only when you set "+EnvLLMBaseURL+".")
		}
	}
	results := make([]result, 1+len(presets)) // the server the user named comes first
	var wg sync.WaitGroup
	for i, p := range presets {
		wg.Go(func() {
			f, err := probePreset(ctx, p, strings.TrimSpace(getenv(EnvLLMModel)))
			switch {
			case f != nil:
				results[1+i].found = f
			case errors.Is(err, errOthersServer) && p.id != "llamacpp": // its port, 8080, is any web server's
				results[1+i].hint = p.name + "'s port is used by another user of this machine; set " + EnvLLMBaseURL + " to use that server."
			case errors.Is(err, errNoToolModel):
				results[1+i].hint = p.name + " has no model that can use tools: run `ollama pull qwen3`, then Check again."
			case p.id == "ollama" && lookPath(p.bin, pathEnv) != "":
				results[1+i].hint = "Start Ollama: run `ollama serve`, then Check again."
			}
		})
	}
	if base := strings.TrimSpace(getenv(EnvLLMBaseURL)); base != "" {
		wg.Go(func() {
			f, err := probeCustom(ctx, base, getenv(EnvLLMModel), getenv(EnvLLMKeyEnv), getenv)
			if err != nil {
				results[0].hint = err.Error()
				return
			}
			results[0].found = f
		})
	}
	wg.Wait()
	var out LLMProbe
	for _, r := range results {
		if r.found != nil {
			out.Found = append(out.Found, *r.found)
		}
		if r.hint != "" {
			out.Hints = append(out.Hints, r.hint)
		}
	}
	out.Hints = append(out.Hints, hints...)
	return out
}

// ollamaBase is the API base for OLLAMA_HOST, when it is this machine: a
// bind address such as 0.0.0.0 means this machine to a client.
func ollamaBase(h string) (string, bool) {
	if !strings.Contains(h, "://") {
		h = "http://" + h
	}
	u, err := url.Parse(h)
	if err != nil {
		return "", false
	}
	host, port := u.Hostname(), cmp.Or(u.Port(), "11434")
	if host != "" && host != "0.0.0.0" && host != "::" && !isLoopback(host) {
		return "", false
	}
	return "http://127.0.0.1:" + port + "/v1", true
}

// isLoopback tells whether host is this machine.
func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

var errNoToolModel = errors.New("no model can use tools")

var errOthersServer = errors.New("the server belongs to another user of this machine")

// isOthersServer is othersServer; tests replace it.
var isOthersServer = othersServer

// probePreset asks a server on this machine for its models; it uses the
// one CNSPEC_LLM_MODEL names when the server has it.
func probePreset(ctx context.Context, p llmPreset, want string) (*Found, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	l := &LLM{BaseURL: p.base, Native: p.native, preset: true}
	var err error
	if p.native {
		l.Models, err = ollamaModels(ctx, l)
	} else {
		l.Models, err = openaiModels(ctx, l)
	}
	if err != nil {
		return nil, err
	}
	if len(l.Models) == 0 {
		return nil, errNoToolModel
	}
	l.Model = bestModel(l.Models).Name
	if want != "" {
		_ = l.SetModel(want) // a model another server has: keep the best here
	}
	return &Found{Spec: Spec{ID: p.id, Name: p.name, Bin: p.bin, Adapter: adapterOpenAI, SystemPrompt: true}, LLM: l}, nil
}

// probeCustom checks the server the user named.
func probeCustom(ctx context.Context, base, model, keyEnv string, getenv func(string) string) (*Found, error) {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("%s must be an http or https URL without user info, e.g. https://llm.example.com/v1", EnvLLMBaseURL)
	}
	l := &LLM{BaseURL: u.String(), KeyEnv: keyEnv}
	if !isLoopback(u.Hostname()) {
		l.Remote = u.Host
		if keyEnv != "" && u.Scheme != "https" {
			return nil, fmt.Errorf("%s sends an API key to %s: use https", EnvLLMKeyEnv, u.Host)
		}
	}
	if keyEnv != "" && getenv(keyEnv) == "" {
		return nil, fmt.Errorf("%s names %s, which is not set", EnvLLMKeyEnv, keyEnv)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*probeTimeout)
	defer cancel()
	l.Models, err = openaiModels(ctx, l)
	if err != nil && model == "" {
		return nil, fmt.Errorf("cannot list the models of %s: %s", u.Host, err)
	}
	switch {
	case model != "":
		l.Model = model
		if !slices.ContainsFunc(l.Models, func(m LLMModel) bool { return m.Name == model }) {
			l.Models = append(l.Models, LLMModel{Name: model})
		}
	case len(l.Models) > 0:
		l.Model = l.Models[0].Name
	default:
		return nil, fmt.Errorf("%s lists no models; set %s", u.Host, EnvLLMModel)
	}
	name := "Model server"
	if l.Remote != "" {
		name += " at " + u.Hostname()
	}
	return &Found{Spec: Spec{ID: "custom", Name: name, Adapter: adapterOpenAI, SystemPrompt: true}, LLM: l}, nil
}

// bestModel is the model to start with: one with room for cnspec's tools;
// then the newest: of one family the higher version (qwen3.5 over qwen3),
// else the one pulled last; then the largest.
func bestModel(ms []LLMModel) LLMModel {
	return slices.MaxFunc(ms, func(a, b LLMModel) int {
		roomA, roomB := a.Context == 0 || a.Context >= smallContext, b.Context == 0 || b.Context >= smallContext
		if roomA != roomB {
			if roomA {
				return 1
			}
			return -1
		}
		famA, verA := modelVersion(a.Name)
		famB, verB := modelVersion(b.Name)
		if famA != "" && famA == famB {
			if c := slices.Compare(verA, verB); c != 0 {
				return c
			}
		}
		if c := a.Modified.Compare(b.Modified); c != 0 {
			return c
		}
		return cmp.Compare(a.Params, b.Params)
	})
}

var versioned = regexp.MustCompile(`^([a-z][a-z-]*?)-?(\d+(?:\.\d+)*)`)

// modelVersion splits a model's name into its family and version:
// "qwen3.5:4b" is qwen, [3 5]; "library/llama3.1" is llama, [3 1].
func modelVersion(name string) (string, []int) {
	name = strings.ToLower(name)
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	name, _, _ = strings.Cut(name, ":")
	m := versioned.FindStringSubmatch(name)
	if m == nil {
		return "", nil
	}
	var ver []int
	for _, p := range strings.Split(m[2], ".") {
		n, _ := strconv.Atoi(p)
		ver = append(ver, n)
	}
	return m[1], ver
}

// openaiModels lists GET {base}/models.
func openaiModels(ctx context.Context, l *LLM) ([]LLMModel, error) {
	var resp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := l.getJSON(ctx, http.MethodGet, l.BaseURL+"/models", nil, &resp); err != nil {
		return nil, err
	}
	var out []LLMModel
	for _, d := range resp.Data {
		if d.ID != "" {
			out = append(out, LLMModel{Name: d.ID})
		}
	}
	return out, nil
}

// ollamaModels lists Ollama's models that can use tools, with their
// context length, from /api/tags and /api/show.
func ollamaModels(ctx context.Context, l *LLM) ([]LLMModel, error) {
	root := strings.TrimSuffix(l.BaseURL, "/v1")
	var tags struct {
		Models []struct {
			Name     string    `json:"name"`
			Modified time.Time `json:"modified_at"`
			Details  struct {
				ParameterSize string `json:"parameter_size"`
			} `json:"details"`
		} `json:"models"`
	}
	if err := l.getJSON(ctx, http.MethodGet, root+"/api/tags", nil, &tags); err != nil {
		return nil, err
	}
	out := make([]*LLMModel, len(tags.Models))
	var wg sync.WaitGroup
	for i, t := range tags.Models {
		wg.Go(func() {
			var show struct {
				Capabilities []string       `json:"capabilities"`
				ModelInfo    map[string]any `json:"model_info"`
			}
			if l.getJSON(ctx, http.MethodPost, root+"/api/show", map[string]any{"model": t.Name}, &show) != nil ||
				!slices.Contains(show.Capabilities, "tools") {
				return
			}
			m := LLMModel{Name: t.Name, Params: paramSize(t.Details.ParameterSize), Modified: t.Modified}
			for k, v := range show.ModelInfo {
				if n, ok := v.(float64); ok && strings.HasSuffix(k, ".context_length") {
					m.Context = int(n)
				}
			}
			out[i] = &m
		})
	}
	wg.Wait()
	var ms []LLMModel
	for _, m := range out {
		if m != nil {
			ms = append(ms, *m)
		}
	}
	return ms, nil
}

// paramSize reads Ollama's "4.0B" or "500M" in billions.
func paramSize(s string) float64 {
	s = strings.TrimSpace(strings.ToUpper(s))
	mult := 1.0
	switch {
	case strings.HasSuffix(s, "B"):
		s = strings.TrimSuffix(s, "B")
	case strings.HasSuffix(s, "M"):
		s, mult = strings.TrimSuffix(s, "M"), 0.001
	}
	f, _ := strconv.ParseFloat(s, 64)
	return f * mult
}

// getJSON makes a request to the server and decodes its JSON answer.
func (l *LLM) getJSON(ctx context.Context, method, u string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := l.request(ctx, method, u, r)
	if err != nil {
		return err
	}
	resp, err := l.client().Do(req)
	if err != nil {
		return l.scrub(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return l.statusError(resp)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

// request is a request to the server, with the API key when one is set.
func (l *LLM) request(ctx context.Context, method, u string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if k := l.key(); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	return req, nil
}

// key is the API key, read from its variable for each request.
func (l *LLM) key() string {
	if l.KeyEnv == "" {
		return ""
	}
	return os.Getenv(l.KeyEnv)
}

// client sends requests to the server: a redirect to another host goes
// without the API key.
func (l *LLM) client() *http.Client {
	base, _ := url.Parse(l.BaseURL)
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	dial := dialer.DialContext
	if l.preset {
		// Checked for each connection: the server may have changed since it
		// was found.
		dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := dialer.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			if a, ok := c.RemoteAddr().(*net.TCPAddr); ok && isOthersServer(a.Port) {
				_ = c.Close()
				return nil, errOthersServer
			}
			return c, nil
		}
	}
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           dial,
			ResponseHeaderTimeout: 5 * time.Minute, // a model may load first
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if base == nil || req.URL.Host != base.Host || req.URL.Scheme != base.Scheme {
				req.Header.Del("Authorization")
			}
			return nil
		},
	}
}

// statusError is a failed answer, in short.
func (l *LLM) statusError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	var e struct {
		Error any `json:"error"`
	}
	msg := strings.TrimSpace(string(b))
	if json.Unmarshal(b, &e) == nil && e.Error != nil {
		switch v := e.Error.(type) {
		case string:
			msg = v
		case map[string]any:
			if m, ok := v["message"].(string); ok {
				msg = m
			}
		}
	}
	return l.scrub(fmt.Errorf("%s: %s", resp.Status, msg))
}

// scrub takes the API key out of an error.
func (l *LLM) scrub(err error) error {
	if k := l.key(); k != "" && strings.Contains(err.Error(), k) {
		return errors.New(strings.ReplaceAll(err.Error(), k, "••••"))
	}
	return err
}

// Note is what the agents panel says about the server: where data goes,
// and a small context.
func (l *LLM) Note() string {
	var notes []string
	if l.Remote != "" {
		notes = append(notes, "sends your questions, query results and findings to "+l.Remote)
	}
	if m := l.model(); m.Context > 0 && m.Context < smallContext {
		notes = append(notes, fmt.Sprintf("%s has a small context (%d tokens): cnspec's tools may not fit; a larger model works better", m.Name, m.Context))
	}
	return strings.Join(notes, "; ")
}
