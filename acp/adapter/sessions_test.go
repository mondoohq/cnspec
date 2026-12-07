// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package adapter

import (
	"context"
	"io"
	"slices"
	"testing"

	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Closing a session forgets it and ends its lifetime alone, so a permission
// request still waiting on the client gives up; a resume replaces a session
// and ends the one it replaces.
func TestCloseSessionForgetsIt(t *testing.T) {
	ctx := context.Background()

	claude := NewClaude(Options{})
	cs := map[acp.SessionId]*claudeSession{}
	for _, id := range []acp.SessionId{"a", "b"} {
		cs[id] = claude.newSession(id, "/w", nil, nil, false)
		claude.add(id, cs[id])
	}
	_, err := claude.CloseSession(ctx, acp.CloseSessionRequest{SessionId: "a"})
	require.NoError(t, err)
	assert.Equal(t, []acp.SessionId{"b"}, claude.order)
	assert.Error(t, cs["a"].life.Err(), "closing a session ends its lifetime")
	assert.NoError(t, cs["b"].life.Err(), "and no other's")
	list, err := claude.ListSessions(ctx, acp.ListSessionsRequest{})
	require.NoError(t, err)
	assert.True(t, slices.EqualFunc(list.Sessions, []acp.SessionId{"b"}, func(s acp.SessionInfo, id acp.SessionId) bool { return s.SessionId == id }))
	assert.False(t, claude.Exited(), "no CLI was started")

	codex := NewCodex(Options{})
	xs := map[acp.SessionId]*codexSession{}
	for _, id := range []acp.SessionId{"a", "b"} {
		xs[id] = &codexSession{owner: codex, id: id}
		xs[id].life, xs[id].end = context.WithCancel(context.Background())
		codex.add(id, xs[id])
	}
	_, err = codex.CloseSession(ctx, acp.CloseSessionRequest{SessionId: "a"})
	require.NoError(t, err)
	assert.Equal(t, []acp.SessionId{"b"}, codex.order)
	assert.Error(t, xs["a"].life.Err())

	require.NoError(t, codex.Close())
	assert.Error(t, xs["b"].life.Err(), "Close ends every session")
	assert.Empty(t, codex.order)
}

type discardCloser struct{ io.Writer }

func (discardCloser) Close() error { return nil }

// A control request that fails to send, or is given up on, does not stay in
// pending.
func TestClaudeControlForgetsUnansweredRequests(t *testing.T) {
	s := &claudeSession{pending: map[string]chan claudeControlResponse{}}
	_, err := s.control(context.Background(), map[string]any{"subtype": "interrupt"})
	require.Error(t, err, "no CLI running")
	assert.Empty(t, s.pending, "a request that failed to send")

	s.proc = &proc{stdin: discardCloser{io.Discard}, exited: make(chan struct{})}
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = s.control(cctx, map[string]any{"subtype": "interrupt"})
	require.Error(t, err, "a cancelled context")
	assert.Empty(t, s.pending, "a request given up on")
}
