// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
	"go.mondoo.com/cnspec/internal/checkdraft"
	"go.mondoo.com/cnspec/internal/textrank"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
	"go.mondoo.com/mql/types"
)

// What cnspec knows besides connectors and results: the policies that
// would run on a target, compliance frameworks, installed providers and
// the MQL schema. The tools that read them (search, policy_details, the
// mql-* tools and version) only read: installing a provider, signing in
// or changing the config stays with the user.

// PolicyRef is a policy the agent can name: its UID, a title when known,
// and where it comes from.
type PolicyRef struct {
	UID    string `json:"uid"`
	Title  string `json:"title,omitempty"`
	Source string `json:"source"`
	URL    string `json:"-"`
}

// FrameworkRef is a compliance framework.
type FrameworkRef struct {
	MRN   string `json:"mrn"`
	Title string `json:"title"`
	State string `json:"state,omitempty"`
}

// ProviderRef is an installed provider.
type ProviderRef struct {
	Name       string   `json:"name"`
	Version    string   `json:"version"`
	Connectors []string `json:"connectors,omitempty"`
}

// About is what version tells: cnspec, its providers and the sign-in.
type About struct {
	Version   string        `json:"cnspec"`
	SignedIn  bool          `json:"signed_in"`
	Space     string        `json:"space,omitempty"`
	Providers []ProviderRef `json:"providers"`
}

// FoundCheck is a check from Mondoo Platform: a bundle with only the check, its
// variants and its policy.
type FoundCheck struct {
	Bundle *policy.Bundle
	Source string
}

// Same tells whether both are the same check of the same policy.
func (c FoundCheck) Same(o FoundCheck) bool {
	id := func(f FoundCheck) [2]string {
		p := f.Bundle.Policies[0]
		return [2]string{cmp.Or(p.Mrn, p.Uid), checkUID(f.Bundle.Queries[0])}
	}
	return id(c) == id(o)
}

// PlatformChecks are what a search of Mondoo Platform found.
type PlatformChecks struct {
	Asked  bool // cnspec is signed in, and there were words to search for
	Checks []FoundCheck
	// Others is how many more it found that do not apply to the active target.
	Others int
	// Unread are policies of which cnspec could not tell whether they apply.
	Unread []string
}

// Catalog is what the host knows besides connectors and results.
type Catalog interface {
	// Policies are the policies a scan of the active target would run.
	Policies(ctx context.Context) ([]PolicyRef, error)
	// PolicyBundle fetches the bundle a policy is in.
	PolicyBundle(ctx context.Context, p PolicyRef) (*policy.Bundle, error)
	// SearchChecks asks Mondoo Platform for checks about the words that fit the
	// active target. It asks nothing when cnspec is not signed in.
	SearchChecks(ctx context.Context, words string) (PlatformChecks, error)
	// FoundChecks are the checks the session's SearchChecks found.
	FoundChecks() []FoundCheck
	// Frameworks are the frameworks of the signed-in space.
	Frameworks(ctx context.Context) ([]FrameworkRef, error)
	Providers() []ProviderRef
	Schema() resources.ResourcesSchema
	About() About
}

// sessionPolicies are the policies the session's scans ran, newest first.
func sessionPolicies(scans []Scan) []PolicyRef {
	var out []PolicyRef
	seen := map[string]bool{}
	for _, s := range slices.Backward(scans) {
		if s.Report == nil || s.Report.Bundle == nil {
			continue
		}
		for _, p := range s.Report.Bundle.Policies {
			uid := p.Uid
			if uid == "" {
				uid = policyUID(p.Mrn)
			}
			if uid == "" || seen[uid] {
				continue
			}
			seen[uid] = true
			out = append(out, PolicyRef{UID: uid, Title: p.Name, Source: fmt.Sprintf("ran in scan %d", s.ID)})
		}
	}
	return out
}

// policyUID is the last part of a policy MRN.
func policyUID(mrn string) string {
	if i := strings.LastIndex(mrn, "/"); i >= 0 {
		return mrn[i+1:]
	}
	return mrn
}

// matchWords tells whether all words of q are in one of the texts.
func matchWords(q string, texts ...string) bool {
	all := strings.ToLower(strings.Join(texts, " "))
	for _, w := range strings.Fields(strings.ToLower(q)) {
		if !strings.Contains(all, w) {
			return false
		}
	}
	return true
}

// policies are the session's and the active target's policies, matching q.
func policies(ctx context.Context, host Host, q string) ([]PolicyRef, error) {
	out := sessionPolicies(host.Scans())
	defaults, err := host.Policies(ctx)
	for _, p := range defaults {
		if !slices.ContainsFunc(out, func(o PolicyRef) bool { return o.UID == p.UID }) {
			out = append(out, p)
		}
	}
	if err != nil && len(out) == 0 {
		return nil, err
	}
	return slices.DeleteFunc(out, func(p PolicyRef) bool { return !matchWords(q, p.UID, p.Title) }), nil
}

func searchCall(ctx context.Context, catalog []forms.Connector, host Host, kind, q, category string) (string, error) {
	var res any
	switch kind {
	case "", "target":
		out, n := searchTargets(catalog, q, category, 10)
		if n == 0 {
			return "", fmt.Errorf("no target matches %q; try fewer or other words", q)
		}
		return out, nil
	case "policy":
		ps, err := policies(ctx, host, q)
		if err != nil {
			return "", err
		}
		if len(ps) == 0 {
			return "", fmt.Errorf("no policy matches %q", q)
		}
		res = map[string]any{"policies": ps, "note": "default policies are what a scan of the active target runs; pass uids to scan's policies to run only some"}
	case "check":
		return checksCall(ctx, host, q, category)
	case "framework":
		var fs []FrameworkRef
		for _, s := range slices.Backward(host.Scans()) {
			if s.Report != nil && s.Report.Bundle != nil {
				for _, f := range s.Report.Bundle.Frameworks {
					if !slices.ContainsFunc(fs, func(o FrameworkRef) bool { return o.MRN == f.Mrn }) {
						fs = append(fs, FrameworkRef{MRN: f.Mrn, Title: f.Name})
					}
				}
			}
		}
		more, err := host.Frameworks(ctx)
		if err != nil && len(fs) == 0 {
			return "", err
		}
		for _, f := range more {
			if !slices.ContainsFunc(fs, func(o FrameworkRef) bool { return o.MRN == f.MRN }) {
				fs = append(fs, f)
			}
		}
		fs = slices.DeleteFunc(fs, func(f FrameworkRef) bool { return !matchWords(q, f.MRN, f.Title) })
		if len(fs) == 0 {
			return "", fmt.Errorf("no framework matches %q", q)
		}
		res = map[string]any{"frameworks": fs}
	case "provider":
		ps := slices.DeleteFunc(host.Providers(), func(p ProviderRef) bool {
			return !matchWords(q, append([]string{p.Name}, p.Connectors...)...)
		})
		if len(ps) == 0 {
			return "", fmt.Errorf("no installed provider matches %q; the user installs providers with /providers install", q)
		}
		res = map[string]any{"providers": ps}
	default:
		return "", fmt.Errorf("searchType must be target, policy, check, framework or provider")
	}
	return jsonText(res), nil
}

// CheckRef is a check of a policy, as search lists it (searchType check).
type CheckRef struct {
	UID    string `json:"uid"`
	Title  string `json:"title"`
	Impact int32  `json:"impact,omitempty"`
	Policy string `json:"policy"`
	MQL    string `json:"mql,omitempty"`
	About  string `json:"about,omitempty"`
	Source string `json:"source"`

	desc string // in full, for the search
	from *policy.Bundle
}

// maxChecks is how many checks search returns at most: enough to
// pick from, small enough for a local model to read.
const maxChecks = 8

// checkUID is a check's UID, or the last part of its MRN.
func checkUID(q *policy.Mquery) string {
	if q.Uid != "" {
		return q.Uid
	}
	return policyUID(q.Mrn)
}

// firstParagraph is the first paragraph of a text, cut to max characters.
func firstParagraph(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "\n\n"); i >= 0 {
		s = s[:i]
	}
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = string(r[:max]) + "…"
	}
	return s
}

// bundleChecks are the checks of a bundle's policies matching q, and of the
// policy named by only when it is set. A group names its checks by UID or
// MRN; the bundle's queries hold their text.
func bundleChecks(b *policy.Bundle, source, only string, seen map[string]bool) []CheckRef {
	if b == nil {
		return nil
	}
	full := map[string]*policy.Mquery{}
	for _, m := range b.Queries {
		if m.Uid != "" {
			full[m.Uid] = m
		}
		if m.Mrn != "" {
			full[m.Mrn] = m
		}
	}
	var out []CheckRef
	for _, p := range b.Policies {
		uid := p.Uid
		if uid == "" {
			uid = policyUID(p.Mrn)
		}
		if only != "" && !strings.EqualFold(uid, only) && p.Mrn != only {
			continue
		}
		for _, g := range p.Groups {
			for _, c := range g.Checks {
				m := c
				if ref := full[c.Uid]; ref != nil && c.Mql == "" && c.Title == "" {
					m = ref
				} else if ref := full[c.Mrn]; ref != nil && c.Mql == "" && c.Title == "" {
					m = ref
				}
				id := checkUID(m)
				if id == "" || seen[id] {
					continue
				}
				desc := m.Desc
				if m.Docs != nil && m.Docs.Desc != "" {
					desc = m.Docs.Desc
				}
				seen[id] = true
				ref := CheckRef{UID: id, Title: m.Title, Policy: uid, MQL: strings.TrimSpace(m.Mql), About: firstParagraph(desc, 400), Source: source, desc: desc, from: b}
				if m.Impact != nil && m.Impact.Value != nil {
					ref.Impact = m.Impact.Value.Value
				}
				out = append(out, ref)
			}
		}
	}
	return out
}

// checksCall finds checks by words in the policies of the session's scans
// and in those a scan of the active target runs, and signed in also in Mondoo
// Platform, so the agent answers "is this a problem" from a policy, not from
// memory.
func checksCall(ctx context.Context, host Host, q, only string) (string, error) {
	q, only = strings.TrimSpace(q), strings.TrimSpace(only)
	if q == "" && only == "" {
		return "", fmt.Errorf("query is required for searchType check: words about the setting, e.g. certificate key or ssh root login")
	}
	all := knownChecks(ctx, host, only)
	found, searched, failed := all.checks, all.policies, all.failed
	res := map[string]any{}
	because := "" // why not all checks were searched, for an error
	if only == "" {
		more, err := host.SearchChecks(ctx, q)
		if err != nil {
			because = "; " + err.Error() + ", so cnspec searched only the policies it has here"
			res["platform"] = strings.TrimPrefix(because, "; ")
		} else if more.Asked {
			searched = append(searched, "Mondoo Platform")
			failed = append(failed, more.Unread...)
			found = append(found, platformChecks(more.Checks, found)...)
			if more.Others > 0 {
				res["for_other_systems"] = more.Others
			}
		}
	}
	if len(searched) == 0 {
		if all.err != nil {
			return "", fmt.Errorf("%w%s", all.err, because)
		}
		if only != "" {
			return "", fmt.Errorf("no policy %q; search with searchType policy lists them", only)
		}
		return "", fmt.Errorf("no policies to search: cnspec could not read %s%s", strings.Join(failed, ", "), because)
	}
	found, exact := rankChecks(found, q)
	if len(found) == 0 {
		return "", fmt.Errorf("no check matches %q in %s%s. Try fewer or other words; if none fits, tell the user that no policy check covers this before you give your own view", q, strings.Join(searched, ", "), because)
	}
	res["note"] = "these checks apply to the active target. Run a check's mql with query for its verdict, then answer with its title and impact"
	if !exact {
		res["note"] = "no check has all these words; these come closest, best first. Use one only if it checks what was asked: run its mql with query. If none does, tell the user that no policy check covers this"
		found = found[:min(len(found), maxChecks)]
	}
	if len(found) > maxChecks {
		res["more"] = len(found) - maxChecks
		found = found[:maxChecks]
	}
	res["checks"] = found
	if len(failed) > 0 {
		res["unread"] = failed
	}
	return jsonText(res), nil
}

// platformChecks are the checks found in Mondoo Platform, without those with
// the uid of a known one.
func platformChecks(found []FoundCheck, known []CheckRef) []CheckRef {
	seen := map[string]bool{}
	for _, c := range known {
		seen[c.UID] = true
	}
	var out []CheckRef
	for _, f := range found {
		out = append(out, bundleChecks(f.Bundle, f.Source, "", seen)...)
	}
	return out
}

// namedChecks are all the checks the agent can name by uid: the known ones and
// those its searches found in Mondoo Platform.
func namedChecks(ctx context.Context, host Host) checkSet {
	res := knownChecks(ctx, host, "")
	res.checks = append(res.checks, platformChecks(host.FoundChecks(), res.checks)...)
	return res
}

// checkSet is every check cnspec knows in this session.
type checkSet struct {
	checks []CheckRef
	// policies are the uids of the policies they are from, and failed those of
	// the policies that could not be read. err says why the active target's
	// policies are unknown.
	policies, failed []string
	err              error
}

// knownChecks are the checks of the policies the session's scans ran and of
// those a scan of the active target runs; only of one policy when only is set.
func knownChecks(ctx context.Context, host Host, only string) checkSet {
	var res checkSet
	seen := map[string]bool{}
	note := func(uid string) {
		if uid != "" && !slices.Contains(res.policies, uid) {
			res.policies = append(res.policies, uid)
		}
	}
	for _, s := range slices.Backward(host.Scans()) {
		if s.Report == nil || s.Report.Bundle == nil {
			continue
		}
		for _, p := range s.Report.Bundle.Policies {
			if p.Uid != "" {
				note(p.Uid)
			} else {
				note(policyUID(p.Mrn))
			}
		}
		res.checks = append(res.checks, bundleChecks(s.Report.Bundle, fmt.Sprintf("ran in scan %d", s.ID), only, seen)...)
	}
	defaults, err := host.Policies(ctx)
	for _, p := range defaults {
		if only != "" && !strings.EqualFold(p.UID, only) {
			continue
		}
		b, berr := host.PolicyBundle(ctx, p)
		if berr != nil {
			res.failed = append(res.failed, p.UID)
			continue
		}
		note(p.UID)
		res.checks = append(res.checks, bundleChecks(b, p.Source, only, seen)...)
	}
	res.err = err
	return res
}

// rankChecks are the checks with all of q's words, or, without one, those that
// share the most telling words (exact is false then), best first. A plain
// request, such as a line of a hardening guide, seldom has only words of the
// check it asks for.
func rankChecks(checks []CheckRef, q string) (out []CheckRef, exact bool) {
	byID := map[string]CheckRef{}
	docs := make([]textrank.Document, len(checks))
	for i, c := range checks {
		if matchWords(q, c.UID, c.Title, c.desc) {
			out = append(out, c)
		}
		byID[c.UID] = c
		docs[i] = textrank.Document{ID: c.UID, Parts: []textrank.WeightedText{
			{Text: c.Title, Weight: 3}, {Text: c.UID, Weight: 1}, {Text: c.desc, Weight: 1}, {Text: c.MQL, Weight: 1},
		}}
	}
	if len(out) > 0 {
		return out, true
	}
	for _, s := range textrank.Build(docs).Search(q, maxChecks) {
		out = append(out, byID[s.ID])
	}
	return out, false
}

// policyDetails describes a policy: from a scan of the session, with its
// scores, or from its bundle.
func policyDetails(ctx context.Context, host Host, name string) (string, error) {
	type score struct {
		Asset string `json:"asset"`
		Score string `json:"score"`
	}
	type details struct {
		UID     string   `json:"uid"`
		MRN     string   `json:"mrn,omitempty"`
		Title   string   `json:"title"`
		Version string   `json:"version,omitempty"`
		Summary string   `json:"summary,omitempty"`
		Checks  int      `json:"checks"`
		Groups  []string `json:"groups,omitempty"`
		Scores  []score  `json:"scores,omitempty"`
		Source  string   `json:"source"`
	}
	describe := func(p *policy.Policy, source string) details {
		d := details{UID: p.Uid, MRN: p.Mrn, Title: p.Name, Version: p.Version, Source: source}
		if d.UID == "" {
			d.UID = policyUID(p.Mrn)
		}
		if p.Docs != nil {
			d.Summary = p.Summary
			if d.Summary == "" {
				d.Summary = p.Docs.Desc
			}
		} else {
			d.Summary = p.Summary
		}
		if len(d.Summary) > 600 {
			d.Summary = d.Summary[:600] + "…"
		}
		for _, g := range p.Groups {
			d.Checks += len(g.Checks)
			if g.Title != "" {
				d.Groups = append(d.Groups, g.Title)
			}
		}
		return d
	}
	match := func(p *policy.Policy) bool {
		uid := p.Uid
		if uid == "" {
			uid = policyUID(p.Mrn)
		}
		n := strings.ToLower(name)
		return strings.EqualFold(uid, name) || p.Mrn == name || strings.Contains(strings.ToLower(p.Name), n)
	}
	for _, s := range slices.Backward(host.Scans()) {
		if s.Report == nil || s.Report.Bundle == nil {
			continue
		}
		for _, p := range s.Report.Bundle.Policies {
			if !match(p) {
				continue
			}
			d := describe(p, fmt.Sprintf("ran in scan %d", s.ID))
			for mrn, r := range s.Report.Reports {
				if sc := r.Scores[p.Mrn]; sc != nil && sc.Type == policy.ScoreType_Result {
					asset := mrn
					if a := s.Report.Assets[mrn]; a != nil {
						asset = a.Name
					}
					d.Scores = append(d.Scores, score{asset, fmt.Sprintf("%d %s", sc.Value, sc.Rating().Letter())})
				}
			}
			return jsonText(d), nil
		}
	}
	defaults, err := host.Policies(ctx)
	i := slices.IndexFunc(defaults, func(p PolicyRef) bool { return strings.EqualFold(p.UID, name) })
	if i < 0 {
		if err != nil {
			return "", err
		}
		return "", fmt.Errorf("no policy %q; search with searchType policy lists them", name)
	}
	bundle, err := host.PolicyBundle(ctx, defaults[i])
	if err != nil {
		return "", err
	}
	for _, p := range bundle.Policies {
		if match(p) || len(bundle.Policies) == 1 {
			return jsonText(describe(p, defaults[i].Source)), nil
		}
	}
	return "", fmt.Errorf("the bundle of %q has no such policy", name)
}

// The mql-* tools read the schema of the installed providers.

func mqlCompile(schema resources.ResourcesSchema, src string) (string, error) {
	bundle, err := mqlc.Compile(src, mqlc.EmptyPropsHandler, mqlc.NewConfig(schema, mql.DefaultFeatures))
	if err != nil {
		res := map[string]any{"compiles": false, "error": err.Error()}
		var s []string
		if bundle != nil {
			for _, d := range bundle.Suggestions {
				s = append(s, d.Field)
			}
		}
		if len(s) == 0 {
			s = similarResources(schema, src)
		}
		if len(s) > 0 {
			res["suggestions"] = s
		}
		return jsonText(res), nil
	}
	var returns []string
	for _, ref := range bundle.CodeV2.Entrypoints() {
		chunk := bundle.CodeV2.Chunk(ref)
		label := bundle.Labels.Labels[bundle.CodeV2.Checksums[ref]]
		returns = append(returns, strings.TrimSpace(label+" "+types.Type(chunk.DereferencedTypeV2(bundle.CodeV2)).Label()))
	}
	res := map[string]any{"compiles": true, "returns": returns, "check": true}
	if err := checkdraft.Verdict(bundle); err != nil {
		res["check"] = "no: " + err.Error()
	}
	return jsonText(res), nil
}

func schemaProviders(schema resources.ResourcesSchema) string {
	count := map[string]int{}
	for _, r := range schema.AllResources() {
		if !r.Private {
			count[r.Provider]++
		}
	}
	versions := schema.AllProviderVersions()
	type row struct {
		Provider  string `json:"provider"`
		Version   string `json:"version,omitempty"`
		Resources int    `json:"resources"`
	}
	var rows []row
	for _, p := range slices.Sorted(mapsKeys(count)) {
		rows = append(rows, row{p, versions[p], count[p]})
	}
	return jsonText(map[string]any{"providers": rows})
}

func mapsKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// providerMatches tells whether a resource's provider is p, by id or by
// its last part (go.mondoo.com/mql/providers/os is os).
func providerMatches(id, p string) bool {
	return p == "" || id == p || strings.HasSuffix(id, "/"+p)
}

func schemaOverview(schema resources.ResourcesSchema, provider, filter string) (string, error) {
	type row struct {
		Name  string `json:"name"`
		Title string `json:"title,omitempty"`
	}
	var rows []row
	for name, r := range schema.AllResources() {
		if r.Private || !providerMatches(r.Provider, provider) || !matchWords(filter, name, r.Title) {
			continue
		}
		rows = append(rows, row{name, r.Title})
	}
	if len(rows) == 0 {
		return "", fmt.Errorf("no resources for provider %q and filter %q; mql-schema-providers lists the providers", provider, filter)
	}
	slices.SortFunc(rows, func(a, b row) int { return strings.Compare(a.Name, b.Name) })
	res := map[string]any{"total": len(rows)}
	if len(rows) > 200 {
		rows, res["note"] = rows[:200], "the first 200; narrow it with filter"
	}
	res["resources"] = rows
	return jsonText(res), nil
}

func schemaResource(schema resources.ResourcesSchema, name string) (string, error) {
	r := schema.Lookup(name)
	if r == nil {
		return "", fmt.Errorf("no resource %q; mql-schema-suggestion finds resources by words", name)
	}
	type field struct {
		Name  string `json:"name"`
		Type  string `json:"type"`
		Title string `json:"title,omitempty"`
	}
	var fields []field
	for n, f := range r.Fields {
		if f.IsPrivate || f.IsEmbedded {
			continue
		}
		fields = append(fields, field{n, types.Type(f.Type).Label(), f.Title})
	}
	slices.SortFunc(fields, func(a, b field) int { return strings.Compare(a.Name, b.Name) })
	res := map[string]any{"name": r.Name, "title": r.Title, "provider": r.Provider, "fields": fields}
	if r.ListType != "" {
		res["list_of"] = r.ListType
	}
	if r.Defaults != "" {
		res["defaults"] = r.Defaults
	}
	if r.Init != nil {
		var args []string
		for _, a := range r.Init.Args {
			args = append(args, a.Name+" "+types.Type(a.Type).Label())
		}
		res["init"] = args
	}
	return jsonText(res), nil
}

func schemaSuggestion(schema resources.ResourcesSchema, q string) (string, error) {
	words := strings.Fields(strings.ToLower(q))
	if len(words) == 0 {
		return "", fmt.Errorf("query is required")
	}
	// partial MQL completes the way the shell and the chat's MQL input do
	if strings.ContainsAny(q, ".{(") {
		if cs := mqlshell.CompleteWith(mqlc.NewConfig(schema, mql.DefaultFeatures), q); len(cs) > 0 {
			return jsonText(map[string]any{"completions": cs}), nil
		}
	}
	type hit struct {
		Name  string `json:"name"`
		Title string `json:"title,omitempty"`
		score int
	}
	var hits []hit
	for name, r := range schema.AllResources() {
		if r.Private {
			continue
		}
		s := 0
		for _, w := range words {
			switch {
			case strings.Contains(strings.ToLower(name), w):
				s += 3
			case strings.Contains(strings.ToLower(r.Title), w):
				s += 2
			}
		}
		if s > 0 {
			hits = append(hits, hit{name, r.Title, s})
		}
		for fn, f := range r.Fields {
			if f.IsPrivate || f.IsEmbedded {
				continue
			}
			fs := 0
			for _, w := range words {
				if strings.Contains(strings.ToLower(fn), w) || strings.Contains(strings.ToLower(f.Title), w) {
					fs++
				}
			}
			if fs == len(words) {
				hits = append(hits, hit{name + "." + fn, f.Title, fs})
			}
		}
	}
	if len(hits) == 0 {
		return "", fmt.Errorf("nothing in the schema matches %q", q)
	}
	slices.SortFunc(hits, func(a, b hit) int {
		if a.score != b.score {
			return b.score - a.score
		}
		if len(a.Name) != len(b.Name) {
			return len(a.Name) - len(b.Name)
		}
		return strings.Compare(a.Name, b.Name)
	})
	hits = hits[:min(len(hits), 20)]
	return jsonText(map[string]any{"matches": hits}), nil
}

var firstIdent = regexp.MustCompile(`^\s*([A-Za-z_][A-Za-z0-9_.]*)`)

// similarResources are resources named like the query's first identifier,
// for a query that does not compile.
func similarResources(schema resources.ResourcesSchema, src string) []string {
	m := firstIdent.FindStringSubmatch(src)
	if m == nil {
		return nil
	}
	id := strings.ToLower(m[1])
	if schema.Lookup(id) != nil {
		return nil // the resource is fine: the error is elsewhere
	}
	stem := id[:min(len(id), max(3, len(id)-2))]
	var out []string
	for name, r := range schema.AllResources() {
		if !r.Private && (strings.HasPrefix(name, stem) || strings.Contains(name, id)) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out[:min(len(out), 8)]
}
