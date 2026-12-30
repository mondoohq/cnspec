// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"sync"
)

// This is the small part of the Model Context Protocol a tool server needs:
// initialize, tools/list and tools/call over newline-delimited JSON-RPC.
// Agents reach it through the stdio bridge (see bridge.go).

// mcpProtocolVersion is the MCP revision this server speaks.
const mcpProtocolVersion = "2025-06-18"

// Tool is one tool the server offers.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations Annotations    `json:"annotations,omitzero"`
	Info        `json:"-"`
	// Call runs the tool. An error becomes a tool result with isError set,
	// which the model sees, rather than a protocol error.
	Call func(ctx context.Context, args json.RawMessage) (string, error) `json:"-"`
}

// MCPServer answers MCP requests with a fixed set of tools.
type MCPServer struct {
	Name, Version string
	// Instructions tell the agent how to use the tools.
	Instructions string
	Tools        []Tool
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Handle answers one message; it returns nil for a notification.
func (s *MCPServer) Handle(ctx context.Context, raw []byte) []byte {
	var req rpcMessage
	if err := json.Unmarshal(raw, &req); err != nil {
		return encode(rpcMessage{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error"}})
	}
	if len(req.ID) == 0 {
		return nil // notifications/initialized, cancellations
	}
	resp := rpcMessage{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": mcpProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": s.Name, "version": s.Version},
		}
		if s.Instructions != "" {
			resp.Result.(map[string]any)["instructions"] = s.Instructions
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": s.Tools}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			resp.Error = &rpcError{-32602, "invalid params"}
			break
		}
		resp.Result = s.call(ctx, p.Name, p.Arguments)
	default:
		resp.Error = &rpcError{-32601, "method not found: " + req.Method}
	}
	return encode(resp)
}

func (s *MCPServer) call(ctx context.Context, name string, args json.RawMessage) map[string]any {
	text, isErr := "unknown tool "+name, true
	for _, t := range s.Tools {
		if t.Name == name {
			if len(args) == 0 || string(args) == "null" {
				args = json.RawMessage("{}")
			}
			out, err := t.Call(ctx, args)
			text, isErr = out, err != nil
			if err != nil {
				text = err.Error()
			}
			break
		}
	}
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isErr,
	}
}

// Serve answers messages read from r on w until r ends and every call is
// answered. Calls of tools that only read run at once; the others run one
// after the other, in the order they came, so that a query which waits for
// the user holds up neither a read nor a ping. notifications/cancelled ends a
// call's context, and the call gets no answer.
func (s *MCPServer) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex // guards the fields below and w
		werr    error
		running = map[string]context.CancelFunc{} // by request id
	)
	answer := func(ctx context.Context, line []byte) {
		out := s.Handle(ctx, line)
		mu.Lock()
		defer mu.Unlock()
		if out == nil || ctx.Err() != nil || werr != nil {
			return
		}
		_, werr = w.Write(append(out, '\n'))
	}
	last := make(chan struct{}) // closed when the last call in order is done
	close(last)

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for sc.Scan() {
		line := append([]byte{}, sc.Bytes()...)
		if len(line) == 0 {
			continue
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name      string          `json:"name"`
				RequestID json.RawMessage `json:"requestId"`
			} `json:"params"`
		}
		_ = json.Unmarshal(line, &req) // Handle answers what does not parse
		mu.Lock()
		err := werr
		if cancel := running[string(req.Params.RequestID)]; cancel != nil && req.Method == "notifications/cancelled" {
			cancel()
		}
		mu.Unlock()
		if err != nil {
			return err
		}
		if req.Method != "tools/call" || len(req.ID) == 0 {
			answer(ctx, line)
			continue
		}

		id := string(req.ID)
		cctx, cancel := context.WithCancel(ctx)
		mu.Lock()
		running[id] = cancel
		mu.Unlock()
		var before, done chan struct{}
		if !s.reads(req.Params.Name) {
			before, done = last, make(chan struct{})
			last = done
		}
		wg.Go(func() {
			defer func() {
				mu.Lock()
				delete(running, id)
				mu.Unlock()
				cancel()
			}()
			if done != nil {
				defer close(done)
				<-before
			}
			if cctx.Err() == nil {
				answer(cctx, line)
			}
		})
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if werr != nil {
		return werr
	}
	return sc.Err()
}

// reads tells whether a tool only reads.
func (s *MCPServer) reads(name string) bool {
	for _, t := range s.Tools {
		if t.Name == name {
			return t.Effect == Reads
		}
	}
	return false
}

func encode(m rpcMessage) []byte {
	b, _ := json.Marshal(m)
	return b
}
