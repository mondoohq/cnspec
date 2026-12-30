// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"go.mondoo.com/cnspec"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/internal/bundle"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/cli/config"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
	"go.mondoo.com/ranger-rpc"
)

// The agent's catalog tools read what cnspec knows: the policies a scan of
// the active target runs (the public registry's defaults for its platform,
// as cnspec scan picks them without a sign-in), frameworks, the installed
// providers and their schema, and the sign-in.

// registryURL is where cnspec scan finds its default policies.
func registryURL() string {
	if u := os.Getenv("REGISTRY_URL"); u != "" {
		return u
	}
	return "https://registry.api.mondoo.com"
}

// catalogState is the host's catalog: what it looked up, kept for the
// session.
type catalogState struct {
	cmu      sync.Mutex
	modes    map[string][]string
	defaults map[string][]agent.PolicyRef // by platform
	last     []agent.PolicyRef
	bundleOf map[string]*policy.Bundle
	// saved are the policy files the user saved checks to in this session,
	// each with its path as the URL
	saved []agent.PolicyRef
	// lookup finds a platform's default policy URLs; tests replace it.
	lookup func(context.Context, *policy.DefaultPoliciesReq) ([]string, error)
	// fetch gets a bundle; tests replace it.
	fetch func(context.Context, string) (*policy.Bundle, error)
	// frameworks lists the signed-in space's frameworks; tests replace it.
	frameworks func(context.Context) ([]agent.FrameworkRef, error)
}

func (h *host) modeConnectors(mode string) []string {
	h.cmu.Lock()
	defer h.cmu.Unlock()
	return h.modes[mode]
}

// assetQuery tells the platform of the active target, as cnspec scan
// asks for its default policies.
const assetQuery = "asset { kind platform runtime version family }"

// Policies are what a scan of the active target runs, and the policies the
// user saved in this session.
func (h *host) Policies(ctx context.Context) ([]agent.PolicyRef, error) {
	refs, err := h.defaultPolicies(ctx)
	h.cmu.Lock()
	defer h.cmu.Unlock()
	return append(slices.Clone(h.saved), refs...), err // the saved ones do not need the registry
}

// addSaved makes a policy file the user saved to known to the tools.
func (h *host) addSaved(file string) {
	h.cmu.Lock()
	defer h.cmu.Unlock()
	if slices.ContainsFunc(h.saved, func(p agent.PolicyRef) bool { return p.URL == file }) {
		return
	}
	h.saved = append(h.saved, agent.PolicyRef{UID: bundle.PolicyUIDForFile(file), URL: file, Source: "saved by the user in this session; a default scan does not run it"})
}

func (h *host) isSaved(url string) bool {
	h.cmu.Lock()
	defer h.cmu.Unlock()
	return slices.ContainsFunc(h.saved, func(p agent.PolicyRef) bool { return p.URL == url })
}

func (h *host) defaultPolicies(ctx context.Context) ([]agent.PolicyRef, error) {
	out, err := h.query(ctx, queryRequestMsg{mql: assetQuery, silent: true})
	if err != nil {
		return nil, fmt.Errorf("cannot tell the active target's platform: %w", err)
	}
	req, err := platformReq(out)
	if err != nil {
		return nil, err
	}
	key := req.Platform + " " + req.Version
	h.cmu.Lock()
	cached, ok := h.defaults[key]
	h.cmu.Unlock()
	if ok {
		return cached, nil
	}
	lookup := h.lookup
	if lookup == nil {
		lookup = registryDefaults
	}
	urls, err := lookup(ctx, defaultsRequest(req))
	if err != nil {
		return nil, registryError(strings.TrimSpace(req.Platform+" "+req.Version), err)
	}
	var refs []agent.PolicyRef
	for _, u := range urls {
		uid := strings.TrimSuffix(strings.TrimSuffix(path.Base(u), ".yaml"), ".mql")
		refs = append(refs, agent.PolicyRef{UID: uid, URL: u, Source: "default for " + strings.TrimSpace(req.Platform+" "+req.Version)})
	}
	if signedIn() {
		for i := range refs {
			refs[i].Source += "; signed in, a scan runs the space's enabled policies instead"
		}
	}
	h.cmu.Lock()
	if h.defaults == nil {
		h.defaults = map[string][]agent.PolicyRef{}
	}
	h.defaults[key], h.last = refs, refs
	h.cmu.Unlock()
	return refs, nil
}

// defaultsRequest is what to ask the registry for a target. A hostname is
// scanned as a domain together with its hosts, and the network policies
// cover both, but the registry lists them under host only: so a domain asks
// for the host's defaults.
func defaultsRequest(req *policy.DefaultPoliciesReq) *policy.DefaultPoliciesReq {
	if req.Platform != "domain" {
		return req
	}
	return &policy.DefaultPoliciesReq{Kind: req.Kind, Platform: "host", Runtime: req.Runtime, Version: req.Version, Family: req.Family}
}

// registryError says why the defaults of a platform are not known: the
// registry has none for it, or cnspec could not ask. The agent tells the
// user which, so the two must not read the same.
func registryError(platform string, err error) error {
	if strings.Contains(err.Error(), "cannot find any policy") {
		return fmt.Errorf("the policy registry has no default policies for %s", platform)
	}
	return fmt.Errorf("cnspec could not reach the policy registry: %w", err)
}

// platformReq reads the asset query's result.
func platformReq(out string) (*policy.DefaultPoliciesReq, error) {
	var v any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		return nil, err
	}
	obj := findPlatform(v)
	if obj == nil {
		return nil, errors.New("the active target has no platform")
	}
	s := func(k string) string { x, _ := obj[k].(string); return x }
	req := &policy.DefaultPoliciesReq{Kind: s("kind"), Platform: s("platform"), Runtime: s("runtime"), Version: s("version")}
	if fam, ok := obj["family"].([]any); ok {
		for _, f := range fam {
			if x, ok := f.(string); ok {
				req.Family = append(req.Family, x)
			}
		}
	}
	return req, nil
}

// findPlatform is the object with the platform field in a result.
func findPlatform(v any) map[string]any {
	switch x := v.(type) {
	case map[string]any:
		if _, ok := x["platform"]; ok {
			return x
		}
		for _, y := range x {
			if o := findPlatform(y); o != nil {
				return o
			}
		}
	case []any:
		for _, y := range x {
			if o := findPlatform(y); o != nil {
				return o
			}
		}
	}
	return nil
}

func registryDefaults(ctx context.Context, req *policy.DefaultPoliciesReq) ([]string, error) {
	client, err := policy.NewPolicyHubClient(registryURL(), ranger.DefaultHttpClient())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	urls, err := client.DefaultPolicies(ctx, req)
	if err != nil {
		return nil, err
	}
	return urls.Urls, nil
}

func (h *host) PolicyBundle(ctx context.Context, p agent.PolicyRef) (*policy.Bundle, error) {
	if h.isSaved(p.URL) { // read each time: the user edits it
		data, err := os.ReadFile(p.URL)
		if err != nil {
			return nil, err
		}
		return policy.BundleFromYAML(data)
	}
	h.cmu.Lock()
	b := h.bundleOf[p.URL]
	fetch := h.fetch
	h.cmu.Unlock()
	if b != nil {
		return b, nil
	}
	if p.URL == "" {
		return nil, fmt.Errorf("no bundle for %s", p.UID)
	}
	if fetch == nil {
		fetch = fetchBundle
	}
	b, err := fetch(ctx, p.URL)
	if err != nil {
		return nil, err
	}
	h.cmu.Lock()
	if h.bundleOf == nil {
		h.bundleOf = map[string]*policy.Bundle{}
	}
	h.bundleOf[p.URL] = b
	h.cmu.Unlock()
	return b, nil
}

// fetchBundle reads a policy bundle from the registry, in memory.
// maxBundle is the largest policy bundle `cnspec agent` reads.
const maxBundle = 16 << 20

func fetchBundle(ctx context.Context, url string) (*policy.Bundle, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := ranger.DefaultHttpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the registry answered %s", res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBundle+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBundle {
		return nil, fmt.Errorf("the policy bundle at %s is over %d MB", url, maxBundle>>20)
	}
	return policy.BundleFromYAML(data)
}

// bundles are the bundle URLs of policy UIDs the agent picked.
func (h *host) bundles(uids []string) ([]string, error) {
	if len(uids) == 0 {
		return nil, nil
	}
	h.cmu.Lock()
	known, looked := append(slices.Clone(h.saved), h.last...), len(h.last) > 0
	h.cmu.Unlock()
	find := func(uid string) int {
		return slices.IndexFunc(known, func(p agent.PolicyRef) bool { return strings.EqualFold(p.UID, uid) })
	}
	if !looked && slices.ContainsFunc(uids, func(uid string) bool { return find(uid) < 0 }) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var err error
		if known, err = h.Policies(ctx); err != nil {
			return nil, err
		}
	}
	var out []string
	for _, uid := range uids {
		i := find(uid)
		if i < 0 {
			return nil, fmt.Errorf("no policy %q for the active target; search with searchType policy lists them", uid)
		}
		out = append(out, known[i].URL)
	}
	return out, nil
}

func (h *host) Frameworks(ctx context.Context) ([]agent.FrameworkRef, error) {
	if h.frameworks != nil {
		return h.frameworks(ctx)
	}
	if !signedIn() {
		return nil, errors.New("frameworks come from Mondoo Platform: the user signs in with /login")
	}
	return nil, errors.New("listing the space's frameworks is not in cnspec agent yet; scans of the signed-in space report theirs")
}

func (h *host) Providers() []agent.ProviderRef {
	return installedProviders()
}

func installedProviders() []agent.ProviderRef {
	active, err := providers.ListActive()
	if err != nil {
		return nil
	}
	var out []agent.ProviderRef
	for _, p := range active {
		if p.Provider == nil || p.Name == "mock" || p.Name == "recording" {
			continue
		}
		r := agent.ProviderRef{Name: p.Name, Version: p.Version}
		for _, c := range p.Connectors {
			r.Connectors = append(r.Connectors, c.Name)
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b agent.ProviderRef) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (h *host) Schema() resources.ResourcesSchema { return providers.Coordinator.Schema() }

func (h *host) About() agent.About {
	return about()
}

func about() agent.About {
	a := agent.About{Version: cnspec.GetVersion(), SignedIn: signedIn(), Providers: installedProviders()}
	if a.SignedIn {
		a.Space = scope()
	}
	return a
}

// scope is the space or organization cnspec is signed in to.
func scope() string {
	opts, err := config.Read()
	if err != nil {
		return ""
	}
	return opts.GetScopeMrn()
}

// signedIn tells whether cnspec is signed in to Mondoo Platform.
var signedIn = func() bool { return scope() != "" }
