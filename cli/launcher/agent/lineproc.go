// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sync"

	acp "github.com/coder/acp-go-sdk"
)

// lineProc is an agent CLI cnspec drives over JSON lines on its stdin and
// stdout, as the Claude Code and Codex adapters do: it starts the process,
// hands on the lines it writes, writes requests, ends the running turn and
// stops the process.
type lineProc struct {
	name string // the CLI, for errors: "claude"
	f    Found
	dir  string // the launcher's private directory
	sink Sink

	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	turn   chan turnEnd // the end of the running turn
	stderr *tail
	exited chan struct{}
	// raw, when set, gets every line the CLI writes (tests record them).
	raw io.Writer
}

// turnEnd is how a turn ended.
type turnEnd struct {
	stop acp.StopReason
	err  error
}

func newLineProc(name string, f Found, dir string, sink Sink) lineProc {
	return lineProc{name: name, f: f, dir: dir, sink: sink, stderr: &tail{}, exited: make(chan struct{})}
}

// start runs the CLI with args and hands each line it writes to line,
// in order; once it exits, a running turn ends with its error.
func (p *lineProc) start(args []string, line func([]byte)) error {
	cmd, err := command(p.f, p.dir, args...)
	if err != nil {
		return err
	}
	cmd.Stderr = p.stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	p.mu.Lock()
	p.cmd, p.stdin = cmd, stdin
	p.mu.Unlock()
	go func() {
		defer close(p.exited)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
		for sc.Scan() {
			b := sc.Bytes()
			if p.raw != nil {
				_, _ = p.raw.Write(append(append([]byte{}, b...), '\n'))
			}
			line(b)
		}
		_ = cmd.Wait()
		p.end(turnEnd{err: fmt.Errorf("%s exited: %s", p.name, p.stderr.String())})
	}()
	return nil
}

// write sends v as one JSON line.
func (p *lineProc) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err = p.stdin.Write(append(b, '\n'))
	return err
}

// update hands the agent's updates to the session.
func (p *lineProc) update(session acp.SessionId, updates []acp.SessionUpdate) {
	for _, u := range updates {
		_ = p.sink.SessionUpdate(context.Background(), acp.SessionNotification{SessionId: session, Update: u})
	}
}

// begin starts a turn; its end comes on the channel.
func (p *lineProc) begin() (chan turnEnd, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.turn != nil {
		return nil, fmt.Errorf("a turn is already running")
	}
	p.turn = make(chan turnEnd, 1)
	return p.turn, nil
}

// end ends the running turn, if there is one.
func (p *lineProc) end(e turnEnd) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.turn != nil {
		p.turn <- e
		p.turn = nil
	}
}

// wait waits for the turn to end; when ctx ends first, it cancels the
// turn and waits for the agent to stop.
func (p *lineProc) wait(ctx context.Context, done chan turnEnd, cancel func()) (acp.PromptResponse, error) {
	select {
	case e := <-done:
		return acp.PromptResponse{StopReason: e.stop}, e.err
	case <-ctx.Done():
		cancel()
		<-done
		return acp.PromptResponse{StopReason: acp.StopReasonCancelled}, nil
	}
}

// Close stops the CLI and its process group.
func (p *lineProc) Close() error {
	p.mu.Lock()
	cmd, stdin := p.cmd, p.stdin
	p.mu.Unlock()
	if stdin != nil {
		stdin.Close()
	}
	if cmd != nil && cmd.Process != nil {
		kill(cmd)
		<-p.exited
	}
	return nil
}

// Exited tells whether the agent's process exited.
func (p *lineProc) Exited() bool {
	p.mu.Lock()
	started := p.cmd != nil
	p.mu.Unlock()
	if !started {
		return false
	}
	select {
	case <-p.exited:
		return true
	default:
		return false
	}
}

// startPiped starts cmd with pipes to its stdin and from its stdout;
// exited is closed once it exited and was waited for.
func startPiped(cmd *exec.Cmd) (stdin io.WriteCloser, stdout io.ReadCloser, exited chan struct{}, err error) {
	if stdin, err = cmd.StdinPipe(); err != nil {
		return nil, nil, nil, err
	}
	if stdout, err = cmd.StdoutPipe(); err != nil {
		return nil, nil, nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, nil, nil, err
	}
	exited = make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	return stdin, stdout, exited, nil
}
