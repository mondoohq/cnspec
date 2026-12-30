// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	acp "github.com/coder/acp-go-sdk"
)

// mcpClient is the client side of the small MCP subset mcp.go serves. The
// model adapter (adapter_openai.go) starts cnspec's stdio bridge with it,
// as every other agent does, so a model server gets the same tools, with
// the same schemas, approvals and secret rules.
type mcpClient struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	exited chan struct{}

	mu      sync.Mutex
	next    int
	pending map[int]chan mcpResponse
	err     error // why the server went away

	instructions string
	tools        []Tool
}

type mcpResponse struct {
	Result json.RawMessage
	Error  *rpcError
}

// startMCP starts the stdio server s in dir, without a shell, and lists
// its tools. dropEnv names variables of cnspec's environment the server
// does not get, such as the one that holds the model server's API key.
var startMCP = func(ctx context.Context, s *acp.McpServerStdio, dir string, dropEnv ...string) (*mcpClient, error) {
	cmd := exec.Command(s.Command, s.Args...)
	cmd.Dir = dir
	cmd.Env = serverEnv(os.Environ(), s, dropEnv)
	cmd.WaitDelay = 2 * time.Second
	ownGroup(cmd)
	stdin, stdout, exited, err := startPiped(cmd)
	if err != nil {
		return nil, fmt.Errorf("cannot start cnspec's tools: %w", err)
	}
	c, err := connectMCP(ctx, stdin, stdout, exited)
	if err != nil {
		kill(cmd)
		return nil, err
	}
	c.cmd = cmd
	return c, nil
}

// serverEnv is the environment of the tools' server: cnspec's, without
// the variables in drop, and the server's own.
func serverEnv(environ []string, s *acp.McpServerStdio, drop []string) []string {
	var env []string
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(drop, name) {
			env = append(env, kv)
		}
	}
	for _, e := range s.Env {
		env = append(env, e.Name+"="+e.Value)
	}
	return env
}

// connectMCP speaks MCP on a server's stdin and stdout: initialize, then
// tools/list. exited is closed when the server is gone.
func connectMCP(ctx context.Context, stdin io.WriteCloser, stdout io.Reader, exited chan struct{}) (*mcpClient, error) {
	c := &mcpClient{stdin: stdin, exited: exited, pending: map[int]chan mcpResponse{}}
	go c.read(stdout)

	var init struct {
		Instructions string `json:"instructions"`
	}
	raw, err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": mcpProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "cnspec model adapter", "version": "1"},
	})
	if err == nil {
		err = json.Unmarshal(raw, &init)
	}
	if err == nil {
		err = c.notify("notifications/initialized", map[string]any{})
	}
	var list struct {
		Tools []Tool `json:"tools"`
	}
	if err == nil {
		raw, err = c.call(ctx, "tools/list", map[string]any{})
	}
	if err == nil {
		err = json.Unmarshal(raw, &list)
	}
	if err != nil {
		c.stdin.Close()
		return nil, fmt.Errorf("cnspec's tools did not start: %w", err)
	}
	c.instructions, c.tools = init.Instructions, list.Tools
	return c, nil
}

// read delivers the server's answers to their calls.
func (c *mcpClient) read(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		var msg struct {
			ID     *int            `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *rpcError       `json:"error"`
		}
		if json.Unmarshal(sc.Bytes(), &msg) != nil || msg.ID == nil {
			continue
		}
		c.mu.Lock()
		ch := c.pending[*msg.ID]
		delete(c.pending, *msg.ID)
		c.mu.Unlock()
		if ch != nil {
			ch <- mcpResponse{msg.Result, msg.Error}
		}
	}
	c.mu.Lock()
	c.err = errors.New("cnspec's tools stopped")
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
	c.mu.Unlock()
}

func (c *mcpClient) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = c.stdin.Write(append(b, '\n'))
	return err
}

func (c *mcpClient) notify(method string, params map[string]any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.write(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// call sends a request and waits for its answer, or for ctx.
func (c *mcpClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	ch := make(chan mcpResponse, 1)
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return nil, c.err
	}
	c.next++
	id := c.next
	c.pending[id] = ch
	err := c.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
	select {
	case r, ok := <-ch:
		if !ok {
			return nil, errors.New("cnspec's tools stopped")
		}
		if r.Error != nil {
			return nil, errors.New(r.Error.Message)
		}
		return r.Result, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		_ = c.notify("notifications/cancelled", map[string]any{"requestId": id})
		return nil, ctx.Err()
	}
}

// callTool runs a tool; isErr tells that the tool refused or failed, which
// the model reads and can correct.
func (c *mcpClient) callTool(ctx context.Context, name string, args json.RawMessage) (text string, isErr bool, err error) {
	raw, err := c.call(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return "", true, err
	}
	var res struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", true, err
	}
	var b strings.Builder
	for _, p := range res.Content {
		b.WriteString(p.Text)
	}
	return b.String(), res.IsError, nil
}

// Close stops the server.
func (c *mcpClient) Close() {
	c.stdin.Close()
	select {
	case <-c.exited:
	case <-time.After(2 * time.Second):
		if c.cmd != nil {
			kill(c.cmd)
		}
		<-c.exited
	}
}
