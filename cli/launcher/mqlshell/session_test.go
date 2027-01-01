// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package mqlshell

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
)

func testSession(t *testing.T, exec func(context.Context, *llx.CodeBundle) (any, error), secrets ...string) (*Session, *int) {
	s := testSchema(t)
	ran := 0
	return NewTestSession("ubuntu", s,
		func(src string) (*llx.CodeBundle, error) {
			return mqlc.Compile(src, nil, mqlc.NewConfig(s, mql.DefaultFeatures))
		},
		func(ctx context.Context, b *llx.CodeBundle) (any, error) { ran++; return exec(ctx, b) },
		secrets...), &ran
}

func TestRunDenied(t *testing.T) {
	s, ran := testSession(t, func(context.Context, *llx.CodeBundle) (any, error) { return "uid=0(root)", nil })
	deny := Rule{Permissions: ResourcePermissions{Deny: []string{"command"}}, Source: "in mondoo.yml"}
	_, err := s.Run(context.Background(), `command("id").stdout`, deny)
	assert.EqualError(t, err, `resource "command" is disabled by permissions.deny in mondoo.yml`)
	assert.Zero(t, *ran, "a denied query never runs")

	// the user's own query runs
	res, err := s.Run(context.Background(), `command("id").stdout`)
	require.NoError(t, err)
	assert.Equal(t, `"uid=0(root)"`, res.JSON)
	assert.Equal(t, 1, *ran)

	// a compile error is returned as it is
	_, err = s.Run(context.Background(), `nosuchresource.field`)
	assert.Error(t, err)
}

func TestRunTimeout(t *testing.T) {
	s, _ := testSession(t, func(ctx context.Context, _ *llx.CodeBundle) (any, error) {
		time.Sleep(time.Second)
		return nil, nil
	})
	s.Timeout = 20 * time.Millisecond
	start := time.Now()
	_, err := s.Run(context.Background(), `users { name }`)
	assert.ErrorIs(t, err, ErrTimeout)
	assert.Less(t, time.Since(start), 500*time.Millisecond)
}

func TestRunTruncates(t *testing.T) {
	s, _ := testSession(t, func(context.Context, *llx.CodeBundle) (any, error) {
		list := make([]any, 2000)
		for i := range list {
			list[i] = map[string]any{"name": "user", "shell": "/bin/bash"}
		}
		return list, nil
	})
	s.MaxBytes = 1000
	res, err := s.Run(context.Background(), `users { name shell }`)
	require.NoError(t, err)
	assert.Len(t, res.JSON, 1000)
	assert.Positive(t, res.Truncated)
}

func TestRunHidesSecrets(t *testing.T) {
	s, _ := testSession(t, func(context.Context, *llx.CodeBundle) (any, error) {
		return map[string]any{"line": "password=hunter2"}, nil
	}, "hunter2")
	res, err := s.Run(context.Background(), `users { name }`)
	require.NoError(t, err)
	assert.NotContains(t, res.JSON, "hunter2")

	s, _ = testSession(t, func(context.Context, *llx.CodeBundle) (any, error) {
		return nil, errors.New("auth failed for hunter2")
	}, "hunter2")
	_, err = s.Run(context.Background(), `users { name }`)
	require.Error(t, err)
	assert.False(t, strings.Contains(err.Error(), "hunter2"))
}

// A secret is hidden however the result writes it.
func TestHide(t *testing.T) {
	const sec = `a&b"c<d>\e`
	html, err := json.Marshal(map[string]any{"line": "password=" + sec, sec: 1})
	require.NoError(t, err)
	for _, text := range []string{
		string(html),
		`"password=a&b\"c<d>\\e"`, // JSON that keeps & < >
		strconv.Quote("x" + sec + "y"),
		"secret: " + base64.StdEncoding.EncodeToString([]byte(sec)),
		"plain " + sec,
	} {
		got := Hide(text, []string{sec})
		assert.Contains(t, got, "••••••", text)
		for _, part := range []string{"a&b", `a\u0026b`, "YSZi"} {
			assert.NotContains(t, got, part, text)
		}
	}
	assert.Equal(t, "••••••!", Hide("hunter2-long!", []string{"hunter2", "hunter2-long"}), "the longest first")
	assert.Equal(t, "ab", Hide("ab", []string{"a", ""}), "too short to look for")

	s, _ := testSession(t, func(context.Context, *llx.CodeBundle) (any, error) {
		return map[string]any{"line": "password=" + sec}, nil
	}, sec)
	res, err := s.Run(context.Background(), `users { name }`)
	require.NoError(t, err)
	assert.JSONEq(t, `{"line":"password=••••••"}`, res.JSON)
}

// RunOn runs a query only on the asset it is for.
func TestRunOn(t *testing.T) {
	s, ran := testSession(t, func(context.Context, *llx.CodeBundle) (any, error) { return "", nil })
	s.WithTestAssets(Asset{Name: "other"})
	_, err := s.RunOn(context.Background(), 0, `users { name }`, 100)
	require.NoError(t, err)
	require.NoError(t, s.Pick(context.Background(), 1))
	_, err = s.RunOn(context.Background(), 0, `users { name }`, 100)
	require.ErrorIs(t, err, ErrOtherAsset)
	assert.Equal(t, 1, *ran)
	_, err = s.RunOn(context.Background(), 1, `users { name }`, 100)
	require.NoError(t, err)
}

// An agent's query that runs commands is found before it runs, under any
// name, and directly or through a field.
func TestNeedsApproval(t *testing.T) {
	s, ran := testSession(t, func(context.Context, *llx.CodeBundle) (any, error) { return "", nil })
	for src, want := range map[string][]string{
		`command("id").stdout`:             {"command"},
		`os.base.command("id").stdout`:     {"command"},
		`powershell("Get-Process").stdout`: {"powershell"},
		`machine.checks { exitcode }`:      {"command"},
		`users { name }`:                   nil,
	} {
		got, err := s.Needs(src, ModeAuto)
		require.NoError(t, err, src)
		assert.Equal(t, want, got.Commands, src)
	}
	assert.Zero(t, *ran, "Needs only compiles")
}

// A query that never finishes is left behind after its timeout; after
// MaxStuck of them the session refuses more until one ends.
func TestStuckQueries(t *testing.T) {
	release := make(chan struct{})
	s, _ := testSession(t, func(context.Context, *llx.CodeBundle) (any, error) { <-release; return "", nil })
	s.Timeout = 10 * time.Millisecond
	for range MaxStuck {
		_, err := s.Run(context.Background(), `users { name }`)
		require.ErrorIs(t, err, ErrTimeout)
	}
	_, err := s.Run(context.Background(), `users { name }`)
	require.ErrorIs(t, err, ErrStuck)
	close(release)
	require.Eventually(t, func() bool { return s.stuck.Load() == 0 }, time.Second, 5*time.Millisecond)
	s.Timeout = time.Second
	_, err = s.Run(context.Background(), `users { name }`)
	require.NoError(t, err)
}
