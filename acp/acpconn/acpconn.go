// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package acpconn builds acp-go-sdk connections for either end of the Agent
// Client Protocol: NewClientSide for a program that drives an ACP agent,
// NewAgentSide for one that serves as an agent (adapter.Serve uses it).
//
// acp-go-sdk v0.20.0's connection constructors start reading before they
// store the connection their handlers use, so a message that arrives at once
// is handled concurrently with that store (a data race the race detector
// reports). These constructors hold the input back until the connection is
// built, which orders the two. They are drop-in replacements for
// acp.NewClientSideConnection and acp.NewAgentSideConnection.
package acpconn

import (
	"io"

	acp "github.com/coder/acp-go-sdk"
)

// NewAgentSide is acp.NewAgentSideConnection with its input held back until
// the connection is built.
func NewAgentSide(agent acp.Agent, out io.Writer, in io.Reader) *acp.AgentSideConnection {
	g := &gatedReader{r: in, open: make(chan struct{})}
	conn := acp.NewAgentSideConnection(agent, out, g)
	close(g.open)
	return conn
}

// NewClientSide is acp.NewClientSideConnection with its input held back
// until the connection is built.
func NewClientSide(client acp.Client, out io.Writer, in io.Reader) *acp.ClientSideConnection {
	g := &gatedReader{r: in, open: make(chan struct{})}
	conn := acp.NewClientSideConnection(client, out, g)
	close(g.open)
	return conn
}

// gatedReader holds back reads until open is closed.
type gatedReader struct {
	r    io.Reader
	open chan struct{}
}

func (g *gatedReader) Read(p []byte) (int, error) {
	<-g.open
	return g.r.Read(p)
}
