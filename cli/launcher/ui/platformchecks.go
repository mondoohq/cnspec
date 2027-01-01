// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
	"go.mondoo.com/cnspec/policy"
	cnspec_upstream "go.mondoo.com/cnspec/upstream"
	"go.mondoo.com/mql/cli/config"
	"go.mondoo.com/mql/providers-sdk/v1/upstream"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/gql"
	"golang.org/x/sync/errgroup"
)

// Signed in, the agent's check search also asks Mondoo Platform, which knows
// the checks of all policies the space can use. Its results have no MQL and no
// platform, so cnspec reads their policies and runs the filters on the active
// target (docs/adr/0030-agent-searches-platform-checks.md).

const (
	// maxPlatformChecks is how many checks that fit the target a search takes.
	maxPlatformChecks = 16
	// maxPlatformPolicies is how many policies a search reads.
	maxPlatformPolicies = 20
	// keptPolicies is how many policies cnspec keeps in memory.
	keptPolicies = 40
	// platformWait is how long a search may take.
	platformWait = 30 * time.Second
)

// platformState is what the searches of Mondoo Platform found, kept for the
// session. catalogState's mutex guards it.
type platformState struct {
	found    []agent.FoundCheck
	policies map[string]*policy.Bundle // by MRN
	order    []string                  // of policies, oldest first
	// search and read ask Mondoo Platform; tests replace them.
	search func(ctx context.Context, words string) ([]cnspec_upstream.FoundCheck, error)
	read   func(ctx context.Context, mrn string) (*policy.Bundle, error)
}

// FoundChecks are the platform's checks the session's searches found.
func (h *host) FoundChecks() []agent.FoundCheck {
	h.cmu.Lock()
	defer h.cmu.Unlock()
	return slices.Clone(h.platform.found)
}

// SearchChecks asks Mondoo Platform for checks that fit the active target.
func (h *host) SearchChecks(ctx context.Context, words string) (agent.PlatformChecks, error) {
	var res agent.PlatformChecks
	words = searchWords(words)
	if !signedIn() || words == "" {
		return res, nil
	}
	res.Asked = true
	ctx, cancel := context.WithTimeout(ctx, platformWait)
	defer cancel()
	search := h.platform.search
	if search == nil {
		search = searchPlatform
	}
	hits, err := search(ctx, words)
	if err != nil {
		return res, platformError(err)
	}
	bundles := h.readPolicies(ctx, hits)
	f := fitter{h: h, known: map[string]bool{}}
	for _, hit := range hits {
		if len(res.Checks) == maxPlatformChecks {
			break
		}
		unknown := "" // a policy of which it is not known whether it fits
		fits := false
		for _, p := range hit.Policies {
			b := bundles[p.Mrn]
			if b == nil {
				unknown = cmp.Or(unknown, p.Name)
				continue
			}
			one := oneCheck(b, p.Mrn, hit)
			if one == nil {
				continue
			}
			ok, err := f.fits(ctx, one)
			if err != nil {
				unknown = cmp.Or(unknown, p.Name)
				continue
			}
			if ok {
				res.Checks = append(res.Checks, agent.FoundCheck{Bundle: one, Source: platformSource(p)})
				fits = true
				break
			}
		}
		switch {
		case fits:
		case unknown != "":
			if !slices.Contains(res.Unread, unknown) {
				res.Unread = append(res.Unread, unknown)
			}
		default:
			res.Others++
		}
	}
	if err := ctx.Err(); err != nil && len(res.Checks) == 0 {
		return res, platformError(err)
	}
	h.cmu.Lock()
	defer h.cmu.Unlock()
	for _, c := range res.Checks {
		if !slices.ContainsFunc(h.platform.found, c.Same) {
			h.platform.found = append(h.platform.found, c)
		}
	}
	return res, nil
}

// searchWords are the words Mondoo Platform takes: it refuses longer searches.
func searchWords(s string) string {
	var out []string
	size := 0
	for _, w := range strings.Fields(s) {
		if len(out) == cnspec_upstream.MaxSearchWords {
			break
		}
		if slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, w) }) {
			continue
		}
		if size += len(w) + 1; size > cnspec_upstream.MaxSearchBytes {
			break
		}
		out = append(out, w)
	}
	return strings.Join(out, " ")
}

func platformSource(p cnspec_upstream.FoundCheckPolicy) string {
	from := "from Mondoo Platform"
	if !p.IsPublic {
		from = "the space's own policy"
	}
	if p.Enabled {
		return from + ", enabled in the space"
	}
	return from + ", not enabled in the space"
}

// platformError says why Mondoo Platform did not search.
func platformError(err error) error {
	switch s := strings.ToLower(err.Error()); {
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("Mondoo Platform did not answer in time") //nolint:staticcheck // a name
	case strings.Contains(s, "permission") || strings.Contains(s, "403"):
		return errors.New("the account cnspec is signed in with may not search the space's checks")
	case strings.Contains(s, "cannot query field") || strings.Contains(s, "unknown type"):
		return errors.New("this Mondoo Platform has no check search yet")
	}
	return fmt.Errorf("Mondoo Platform did not search: %w", err) //nolint:staticcheck // a name
}

// readPolicies gets the policies of the hits, those of the best hits first. A
// policy that cannot be read is not in the result.
func (h *host) readPolicies(ctx context.Context, hits []cnspec_upstream.FoundCheck) map[string]*policy.Bundle {
	out := map[string]*policy.Bundle{}
	var missing []string
	h.cmu.Lock()
	read := h.platform.read
	for _, hit := range hits {
		for _, p := range hit.Policies {
			if b := h.platform.policies[p.Mrn]; b != nil {
				out[p.Mrn] = b
			} else if len(missing) < maxPlatformPolicies && !slices.Contains(missing, p.Mrn) {
				missing = append(missing, p.Mrn)
			}
		}
	}
	h.cmu.Unlock()
	if read == nil {
		read = readPlatformPolicy
	}
	got := make([]*policy.Bundle, len(missing))
	var g errgroup.Group
	g.SetLimit(4)
	for i, mrn := range missing {
		g.Go(func() error {
			got[i], _ = read(ctx, mrn) // without it, the search names the policy as unread
			return nil
		})
	}
	_ = g.Wait()

	h.cmu.Lock()
	defer h.cmu.Unlock()
	s := &h.platform
	if s.policies == nil {
		s.policies = map[string]*policy.Bundle{}
	}
	for i, mrn := range missing {
		if got[i] == nil {
			continue
		}
		out[mrn] = got[i]
		if s.policies[mrn] == nil {
			s.order = append(s.order, mrn)
		}
		s.policies[mrn] = got[i]
	}
	for len(s.order) > keptPolicies {
		delete(s.policies, s.order[0])
		s.order = s.order[1:]
	}
	return out
}

// oneCheck is a bundle with only the found check, its variants and the group
// it is in, so that the session does not keep whole policies. It is nil when
// the policy does not have the check.
func oneCheck(b *policy.Bundle, policyMrn string, hit cnspec_upstream.FoundCheck) *policy.Bundle {
	full := map[string]*policy.Mquery{}
	for _, q := range b.Queries {
		if q.Uid != "" {
			full[q.Uid] = q
		}
		if q.Mrn != "" {
			full[q.Mrn] = q
		}
	}
	text := func(q *policy.Mquery) *policy.Mquery {
		if q.Mql != "" || len(q.Variants) > 0 {
			return q
		}
		return cmp.Or(full[q.Mrn], full[q.Uid])
	}
	for _, p := range b.Policies {
		if p.Mrn != policyMrn && (p.Mrn != "" || p.Uid != path.Base(policyMrn)) {
			continue
		}
		for _, g := range p.Groups {
			for _, c := range g.Checks {
				q := text(c)
				if q == nil || c.Mrn != hit.Mrn && q.Title != hit.Title {
					continue
				}
				out := &policy.Bundle{Queries: []*policy.Mquery{q}, Policies: []*policy.Policy{{
					Uid: p.Uid, Mrn: p.Mrn, Name: p.Name, Version: p.Version, Strict: p.Strict, Require: p.Require, Props: p.Props,
					Groups: []*policy.PolicyGroup{{Title: g.Title, Filters: g.Filters, Checks: []*policy.Mquery{c}}},
				}}}
				for _, v := range q.Variants {
					if vq := cmp.Or(full[v.Mrn], full[v.Uid]); vq != nil {
						out.Queries = append(out.Queries, vq)
					}
				}
				return out
			}
		}
	}
	return nil
}

// fitter tells whether checks apply to the active target, as a scan picks them.
type fitter struct {
	h     *host
	known map[string]bool // by filter
}

// fits tells whether a scan of the active target runs the check of a oneCheck
// bundle: its group's filters match, and its own or those of a variant.
func (f fitter) fits(ctx context.Context, b *policy.Bundle) (bool, error) {
	q := b.Queries[0]
	for _, fs := range []*policy.Filters{b.Policies[0].Groups[0].Filters, q.Filters} {
		if ok, err := f.match(ctx, fs); err != nil || !ok {
			return false, err
		}
	}
	if len(q.Variants) == 0 {
		return true, nil
	}
	var failed error
	for _, v := range b.Queries[1:] {
		ok, err := f.match(ctx, v.Filters)
		if ok {
			return true, nil
		}
		failed = cmp.Or(failed, err)
	}
	return false, failed
}

// match tells whether one of the filters is true; none at all match.
func (f fitter) match(ctx context.Context, fs *policy.Filters) (bool, error) {
	if fs == nil || len(fs.Items) == 0 {
		return true, nil
	}
	var failed error
	for _, item := range fs.Items {
		mql := strings.TrimSpace(item.Mql)
		if mql == "" {
			continue
		}
		ok, seen := f.known[mql]
		if !seen {
			// the agent's rules hold, but nobody is asked for a search: a
			// filter that needs approval leaves the check out
			r, err := f.h.run(ctx, queryRequestMsg{mql: mql, quiet: true, unasked: true})
			if err = cmp.Or(err, r.err); err != nil {
				failed = err
				continue
			}
			ok = r.verdict == mqlshell.Pass
			f.known[mql] = ok
		}
		if ok {
			return true, nil
		}
	}
	return false, failed
}

func searchPlatform(ctx context.Context, words string) ([]cnspec_upstream.FoundCheck, error) {
	opts, err := config.Read()
	if err != nil {
		return nil, err
	}
	httpClient, err := opts.GetHttpClient()
	if err != nil {
		return nil, err
	}
	client, err := gql.NewClient(&upstream.UpstreamConfig{
		SpaceMrn:    opts.GetScopeMrn(),
		ApiEndpoint: opts.UpstreamApiEndpoint(),
		ApiProxy:    opts.APIProxy,
		Creds:       opts.GetServiceCredential(),
	}, httpClient)
	if err != nil {
		return nil, err
	}
	return cnspec_upstream.SearchChecks(ctx, client, opts.GetScopeMrn(), words, cnspec_upstream.MaxSearchLimit)
}

func readPlatformPolicy(ctx context.Context, mrn string) (*policy.Bundle, error) {
	opts, err := config.Read()
	if err != nil {
		return nil, err
	}
	auth, err := upstream.NewServiceAccountRangerPlugin(opts.GetServiceCredential())
	if err != nil {
		return nil, err
	}
	httpClient, err := opts.GetHttpClient()
	if err != nil {
		return nil, err
	}
	client, err := policy.NewPolicyHubClient(opts.UpstreamApiEndpoint(), httpClient, auth)
	if err != nil {
		return nil, err
	}
	return client.GetBundle(ctx, &policy.Mrn{Mrn: mrn})
}
