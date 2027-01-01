// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
	"go.mondoo.com/cnspec/internal/bundle"
	"go.mondoo.com/cnspec/policy"
	cnspec_upstream "go.mondoo.com/cnspec/upstream"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers-sdk/v1/mqlr/lrcore"
)

func filters(mql ...string) *policy.Filters {
	f := &policy.Filters{Items: map[string]*policy.Mquery{}}
	for i, s := range mql {
		f.Items[fmt.Sprint(i)] = &policy.Mquery{Mql: s}
	}
	return f
}

const (
	polMrn   = "//policy.api.mondoo.app/policies/"
	queryMrn = "//policy.api.mondoo.app/queries/"
	linux    = `asset.platform == "linux"`
	windows  = `asset.platform == "windows"`
)

// platformPolicy is a policy as Mondoo Platform gives it: with MRNs only.
func platformPolicy(name string, group *policy.Filters, q *policy.Mquery, more ...*policy.Mquery) *policy.Bundle {
	return &policy.Bundle{
		Queries: append([]*policy.Mquery{q, {Mrn: queryMrn + "another", Title: "Another", Mql: "true"}}, more...),
		Policies: []*policy.Policy{{Mrn: polMrn + name, Name: name, Groups: []*policy.PolicyGroup{{
			Title: "G", Filters: group, Checks: []*policy.Mquery{{Mrn: queryMrn + "another"}, {Mrn: q.Mrn}}}}}},
	}
}

func foundIn(check, title string, policies ...string) cnspec_upstream.FoundCheck {
	f := cnspec_upstream.FoundCheck{Mrn: queryMrn + check, Title: title}
	for _, p := range policies {
		f.Policies = append(f.Policies, cnspec_upstream.FoundCheckPolicy{Mrn: polMrn + p, Name: p, IsPublic: true})
	}
	return f
}

func TestSearchPlatformChecks(t *testing.T) {
	m, _ := cliModel(t)
	lr, err := lrcore.Resolve("../mqlshell/testdata/shell.lr", os.ReadFile)
	require.NoError(t, err)
	schema, err := lrcore.Schema(lr)
	require.NoError(t, err)
	var ran []string
	m.shell.connect = func(command) (*mqlshell.Session, error) {
		return mqlshell.NewTestSession("box", schema,
			func(src string) (*llx.CodeBundle, error) {
				return mqlc.Compile(src, nil, mqlc.NewConfig(schema, mql.DefaultFeatures))
			},
			func(_ context.Context, b *llx.CodeBundle) (any, error) {
				ran = append(ran, b.Source)
				return !strings.Contains(b.Source, "windows"), nil
			}), nil
	}
	h := m.agent.host
	var mu sync.Mutex
	var asked, read []string
	policies := map[string]*policy.Bundle{}
	var hits []cnspec_upstream.FoundCheck
	var searchErr error
	h.platform.search = func(_ context.Context, words string) ([]cnspec_upstream.FoundCheck, error) {
		asked = append(asked, words)
		return hits, searchErr
	}
	h.platform.read = func(_ context.Context, mrn string) (*policy.Bundle, error) {
		mu.Lock()
		defer mu.Unlock()
		read = append(read, strings.TrimPrefix(mrn, polMrn))
		if b := policies[strings.TrimPrefix(mrn, polMrn)]; b != nil {
			return b, nil
		}
		return nil, errors.New("gone")
	}
	search := func(words string) (agent.PlatformChecks, error) {
		t.Helper()
		ran = nil
		msgs := make(chan tea.Msg, 8)
		h.send = func(msg tea.Msg) { msgs <- msg }
		type res struct {
			found agent.PlatformChecks
			err   error
		}
		done := make(chan res, 1)
		go func() {
			found, err := h.SearchChecks(context.Background(), words)
			done <- res{found, err}
		}()
		for {
			select {
			case msg := <-msgs:
				_, cmd := m.Update(msg)
				drive(m, cmd)
			case r := <-done:
				return r.found, r.err
			}
		}
	}
	prev := signedIn
	t.Cleanup(func() { signedIn = prev })

	signedIn = func() bool { return false }
	res, err := search("root login")
	require.NoError(t, err)
	assert.False(t, res.Asked)
	assert.Empty(t, asked, "nothing leaves this computer without a sign-in")

	signedIn = func() bool { return true }
	q := func(uid, title, mql string) *policy.Mquery {
		return &policy.Mquery{Mrn: queryMrn + uid, Title: title, Mql: mql}
	}
	policies["win"] = platformPolicy("win", filters(windows), q("root-win", "No root login", "users.length == 1"))
	policies["lin"] = platformPolicy("lin", filters(windows, linux), q("root-lin", "No root login", "users.length == 2"))
	policies["cmd"] = platformPolicy("cmd", filters(`command("id").stdout == "x"`), q("cmd", "Needs a command", "users.length == 3"))
	withVariants := q("var", "With variants", "")
	withVariants.Variants = []*policy.ObjectRef{{Mrn: queryMrn + "var-win"}, {Mrn: queryMrn + "var-lin"}}
	vWin, vLin := q("var-win", "", "users.length == 4"), q("var-lin", "", "users.length == 5")
	vWin.Filters, vLin.Filters = filters(windows), filters(linux)
	policies["var"] = platformPolicy("var", nil, withVariants, vWin, vLin)
	hits = []cnspec_upstream.FoundCheck{
		foundIn("root-win", "No root login", "win", "lin"), // one result for the same title
		foundIn("root-win", "No root login", "win"),
		foundIn("cmd", "Needs a command", "cmd"),
		foundIn("x", "Unreadable", "gone"),
		foundIn("var", "With variants", "var"),
	}
	hits[4].Policies[0].IsPublic, hits[4].Policies[0].Enabled = false, true
	entries := len(m.agent.entries)
	res, err = search("root login Root")
	require.NoError(t, err)
	assert.Equal(t, []string{"root login"}, asked)
	assert.True(t, res.Asked)
	assert.Equal(t, 1, res.Others, "only for another platform")
	assert.Equal(t, []string{"cmd", "gone"}, res.Unread)
	assert.Empty(t, m.agent.asks, "a search asks the user nothing")
	assert.NotContains(t, strings.Join(ran, "\n"), "command", "it did not run")
	assert.Len(t, m.agent.entries, entries, "the filters are not in the chat")
	windowsRuns := 0
	for _, s := range ran {
		if s == windows {
			windowsRuns++
		}
	}
	assert.Equal(t, 1, windowsRuns, "each filter runs once in a search")
	require.Len(t, res.Checks, 2)
	assert.Equal(t, "from Mondoo Platform, not enabled in the space", res.Checks[0].Source)
	assert.Equal(t, "the space's own policy, enabled in the space", res.Checks[1].Source)
	c, err := bundle.CopyCheck(res.Checks[0].Bundle, "lin", "root-lin")
	require.NoError(t, err)
	src, err := c.Sources()
	require.NoError(t, err)
	assert.Equal(t, "users.length == 2", src[0].MQL, "the one for this platform")
	c, err = bundle.CopyCheck(res.Checks[1].Bundle, "var", "var")
	require.NoError(t, err)
	src, err = c.Sources()
	require.NoError(t, err)
	assert.Contains(t, src, bundle.Source{MQL: "users.length == 5", Props: map[string]string{}})
	for _, f := range res.Checks {
		assert.NotContains(t, f.Bundle.Queries, policies["lin"].Queries[1], "only the check is kept")
	}

	read = nil
	_, err = search("again")
	require.NoError(t, err)
	assert.Equal(t, []string{"gone"}, read, "policies are kept")
	assert.Len(t, h.FoundChecks(), 2)

	for msg, want := range map[string]string{
		"rpc error: code = PermissionDenied desc = permission denied":    "may not search",
		`Cannot query field "searchQueries" on type "Query".`:            "no check search yet",
		"Post \"https://example.com/query\": dial tcp: no route to host": "did not search: Post",
	} {
		searchErr = errors.New(msg)
		res, err = search("root")
		assert.ErrorContains(t, err, want)
		assert.True(t, res.Asked)
	}
}

func TestPlatformPoliciesKept(t *testing.T) {
	h := &host{}
	h.platform.read = func(_ context.Context, mrn string) (*policy.Bundle, error) { return &policy.Bundle{}, nil }
	for i := range 3 {
		var hits []cnspec_upstream.FoundCheck
		for j := range 30 {
			hits = append(hits, foundIn("q", "Q", fmt.Sprintf("p%d-%d", i, j)))
		}
		assert.Len(t, h.readPolicies(context.Background(), hits), maxPlatformPolicies)
	}
	assert.Len(t, h.platform.policies, keptPolicies)
	assert.NotContains(t, h.platform.policies, polMrn+"p0-0")
}

func TestSearchWords(t *testing.T) {
	assert.Equal(t, "a b c", searchWords(" a  b\nA c "))
	assert.Len(t, strings.Fields(searchWords("1 2 3 4 5 6 7 8 9 10 11 12 13 14")), cnspec_upstream.MaxSearchWords)
	assert.Empty(t, searchWords(strings.Repeat("x", 501)))
}
