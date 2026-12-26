// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// The agent starts MCP servers itself, as child processes speaking stdio.
// To reach the tools of the running launcher, it starts this cnspec binary
// with the hidden bridge command, which relays stdio to a unix socket the
// launcher listens on. The socket lives in a private temporary directory
// (0700, socket 0600), under a parent no other user can write to where there
// is one (listenParents), and the bridge has to present a random token first,
// which it reads from a file in that directory (0600): the token is never
// on a command line or in an environment another process can list. The
// directory also holds the configs cnspec generates for the agents, and
// their empty working directory.
//
// Every ACP agent supports stdio MCP servers; HTTP is optional. The socket
// also opens no port another local user could reach.

// BridgeCommand is the hidden cnspec command that runs the bridge.
const BridgeCommand = "agent-mcp" // short: cobra pads the help to the longest name, hidden ones too

// Environment of the bridge process: paths, never the token itself.
const (
	EnvSocket    = "CNSPEC_UI_MCP_SOCKET"
	EnvTokenFile = "CNSPEC_UI_MCP_TOKEN_FILE"
)

// Listener serves an MCPServer on a private unix socket.
type Listener struct {
	dir, socket, token string
	ln                 net.Listener
}

// Dir is the listener's private directory, for configs and the agents'
// working directory.
func (l *Listener) Dir() string { return l.dir }

// WorkDir is the empty directory agents run in: no project config of the
// user's folder applies to them.
func WorkDir(dir string) string { return filepath.Join(dir, "work") }

// writePrivate writes a file only its owner can read, failing if it
// exists.
func writePrivate(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Listen starts serving srv for bridges that know the token.
func Listen(ctx context.Context, srv *MCPServer) (*Listener, error) {
	var l *Listener
	var err error
	for _, parent := range listenParents() {
		if l, err = listenIn(ctx, parent, srv); err == nil {
			return l, nil // else e.g. the path is too long for a socket
		}
	}
	return nil, err
}

// listenParents are the directories to create the listener's directory in, in
// order. Agents look for instruction files (AGENTS.md, GEMINI.md) in the
// parents of their working directory, so a parent that only the user writes to
// comes before a temporary directory that all users share: the user's runtime
// directory, then the user's cache directory. The temporary directory ("") is
// the last resort, and the only one where it is the user's own (macOS,
// Windows).
func listenParents() []string {
	if runtime.GOOS == "windows" || onlyMine(os.TempDir()) {
		return []string{""}
	}
	var out []string
	if dir := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(dir) && onlyMine(dir) {
		out = append(out, dir)
	}
	// A home that is not the user's (sudo keeps HOME) gets no files.
	if home, err := os.UserHomeDir(); err == nil && onlyMine(home) {
		if cache, err := os.UserCacheDir(); err == nil {
			dir := filepath.Join(cache, "cnspec")
			if os.MkdirAll(dir, 0o700) == nil && onlyMine(dir) {
				out = append(out, dir)
			}
		}
	}
	return append(out, "")
}

// onlyMine tells whether dir is a directory of the user that no one else can
// write to.
func onlyMine(dir string) bool {
	fi, err := os.Stat(dir)
	return err == nil && fi.IsDir() && fi.Mode().Perm()&0o022 == 0 && isMine(fi)
}

// listenIn is Listen with its directory in parent.
func listenIn(ctx context.Context, parent string, srv *MCPServer) (*Listener, error) {
	dir, err := os.MkdirTemp(parent, "cnspec-agent-mcp-")
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	sock := filepath.Join(dir, "mcp.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		ln.Close()
		os.RemoveAll(dir)
		return nil, err
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		ln.Close()
		os.RemoveAll(dir)
		return nil, err
	}
	l := &Listener{dir: dir, socket: sock, token: hex.EncodeToString(b), ln: ln}
	if err := os.Mkdir(WorkDir(dir), 0o700); err != nil {
		l.Close()
		return nil, err
	}
	if err := writePrivate(filepath.Join(dir, "token"), []byte(l.token)); err != nil {
		l.Close()
		return nil, err
	}
	go l.accept(ctx, srv)
	return l, nil
}

func (l *Listener) accept(ctx context.Context, srv *MCPServer) {
	for {
		conn, err := l.ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			r := bufio.NewReader(conn)
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			line, err := r.ReadString('\n')
			if err != nil || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(line)), []byte(l.token)) != 1 {
				// Closing with unread input resets the connection, and the
				// bridge reports an error instead of the end. Let it leave
				// first; the read deadline still applies.
				if c, ok := conn.(*net.UnixConn); ok {
					_ = c.CloseWrite()
					_, _ = io.Copy(io.Discard, r)
				}
				return
			}
			_ = conn.SetReadDeadline(time.Time{})
			_ = srv.Serve(ctx, r, conn)
		}()
	}
}

// Close stops listening and removes the socket.
func (l *Listener) Close() error {
	err := l.ln.Close()
	os.RemoveAll(l.dir)
	return err
}

// StdioServer is how an agent starts the bridge.
type StdioServer struct {
	Name    string
	Command string
	Args    []string
	Env     map[string]string
}

// Server describes the bridge for the agent, run by the binary at self.
func (l *Listener) Server(self string) StdioServer {
	return StdioServer{
		Name:    "cnspec",
		Command: self,
		Args:    []string{BridgeCommand},
		// The bridge must start at once: no update check.
		Env: map[string]string{EnvSocket: l.socket, EnvTokenFile: filepath.Join(l.dir, "token"), "MONDOO_AUTO_UPDATE": "false"},
	}
}

// RunBridge relays stdin and stdout to the launcher's socket, named in the
// environment. It is the hidden bridge command.
func RunBridge(stdin io.Reader, stdout io.Writer) error {
	sock, tokenFile := os.Getenv(EnvSocket), os.Getenv(EnvTokenFile)
	if sock == "" || tokenFile == "" {
		return errors.New("this command is started by `cnspec agent`")
	}
	b, err := os.ReadFile(tokenFile)
	if err != nil {
		return err
	}
	token := strings.TrimSpace(string(b))
	conn, err := net.Dial("unix", sock)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, token+"\n"); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(conn, stdin)
		// the agent closed its side: let the launcher see the end
		if c, ok := conn.(*net.UnixConn); ok {
			_ = c.CloseWrite()
		}
	}()
	// relay answers until the launcher closes the connection
	_, err = io.Copy(stdout, conn)
	return err
}
