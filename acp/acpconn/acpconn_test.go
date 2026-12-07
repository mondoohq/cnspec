// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package acpconn_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/stretchr/testify/require"

	"go.mondoo.com/cnspec/acp/acpconn"
)

// agent answers initialize; nothing else is called.
type agent struct{ acp.Agent }

func (agent) Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{
		ProtocolVersion: acp.ProtocolVersionNumber,
		AgentInfo:       &acp.Implementation{Name: "test-agent", Version: "1"},
	}, nil
}

// client takes no calls.
type client struct{ acp.Client }

// TestBothSides connects a client and an agent built here and runs
// initialize through them.
func TestBothSides(t *testing.T) {
	c2aR, c2aW := io.Pipe()
	a2cR, a2cW := io.Pipe()
	t.Cleanup(func() {
		_ = c2aW.Close()
		_ = a2cW.Close()
	})
	acpconn.NewAgentSide(agent{}, a2cW, c2aR)
	conn := acpconn.NewClientSide(client{}, c2aW, a2cR)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := conn.Initialize(ctx, acp.InitializeRequest{ProtocolVersion: acp.ProtocolVersionNumber})
	require.NoError(t, err)
	require.Equal(t, "test-agent", resp.AgentInfo.Name)
}

// TestInputWaiting has the request in the agent's input before the
// connection is built: the held-back input is read once it is.
func TestInputWaiting(t *testing.T) {
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}` + "\n")
	outR, outW := io.Pipe()
	t.Cleanup(func() { _ = outW.Close() })
	acpconn.NewAgentSide(agent{}, outW, in)

	line := make(chan string, 1)
	go func() {
		s := bufio.NewScanner(outR)
		if s.Scan() {
			line <- s.Text()
		}
		close(line)
	}()
	select {
	case l := <-line:
		var m struct {
			ID     int `json:"id"`
			Result struct {
				AgentInfo struct {
					Name string `json:"name"`
				} `json:"agentInfo"`
			} `json:"result"`
		}
		require.NoError(t, json.Unmarshal([]byte(l), &m), l)
		require.Equal(t, 1, m.ID)
		require.Equal(t, "test-agent", m.Result.AgentInfo.Name)
	case <-time.After(10 * time.Second):
		t.Fatal("no answer to initialize")
	}
}
