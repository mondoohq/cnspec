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

// Serve answers messages read from r on w until r ends.
func (s *MCPServer) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	var mu sync.Mutex
	for sc.Scan() {
		line := append([]byte{}, sc.Bytes()...)
		if len(line) == 0 {
			continue
		}
		if out := s.Handle(ctx, line); out != nil {
			mu.Lock()
			_, err := w.Write(append(out, '\n'))
			mu.Unlock()
			if err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

func encode(m rpcMessage) []byte {
	b, _ := json.Marshal(m)
	return b
}
