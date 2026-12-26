// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"crypto/sha256"
	"crypto/subtle"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/cockroachdb/errors"
)

// minAPITokenLength is the shortest token serve-api starts with.
const minAPITokenLength = 32

// errNoAPIAccess is returned when serve-api is started without a way to tell
// who may use it.
var errNoAPIAccess = errors.New("serve-api needs --token-file-path or --socket: " +
	"with a token file, requests have to send the token as 'Authorization: Bearer <token>'; " +
	"with a socket, only the user that runs serve-api can connect")

// apiAccess checks that serve-api was started with a socket or a token, and
// returns the wrapper that makes a handler check the token.
func apiAccess(socketPath, tokenPath string) (func(http.Handler) http.Handler, error) {
	if tokenPath != "" {
		token, err := readAPIToken(tokenPath)
		if err != nil {
			return nil, err
		}
		return func(next http.Handler) http.Handler { return requireToken(token, next) }, nil
	}
	if socketPath == "" {
		return nil, errNoAPIAccess
	}
	return func(next http.Handler) http.Handler { return next }, nil
}

// readAPIToken reads the token that requests have to send. Space around it,
// such as a newline at the end of the file, is not part of the token.
func readAPIToken(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", errors.Wrap(err, "failed to read the API token")
	}
	token := strings.TrimSpace(string(data))
	if len(token) < minAPITokenLength {
		return "", errors.Newf("the API token in %s is too short, it needs at least %d characters", path, minAPITokenLength)
	}
	return token, nil
}

// requireToken answers a request with 401 unless it sends the token as a bearer
// token.
func requireToken(token string, next http.Handler) http.Handler {
	want := sha256.Sum256([]byte(token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, got, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		sum := sha256.Sum256([]byte(strings.TrimSpace(got)))
		if !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare(sum[:], want[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "missing or wrong API token", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ownerSocket is a unix socket listener that removes its file when it closes.
type ownerSocket struct {
	net.Listener
	path string
}

// Addr is the path of the socket. The listener itself reports the path it was
// created at.
func (s *ownerSocket) Addr() net.Addr {
	return &net.UnixAddr{Name: s.path, Net: "unix"}
}

func (s *ownerSocket) Close() error {
	err := s.Listener.Close()
	_ = os.Remove(s.path)
	return err
}

// listenOwnerSocket listens on a unix socket that only the current user can
// connect to. A socket that an earlier process left behind is replaced.
func listenOwnerSocket(path string) (net.Listener, error) {
	if runtime.GOOS == "windows" {
		return nil, errors.New("--socket is not supported on Windows, use --token-file-path")
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, errors.Newf("%s exists and is not a socket", path)
		}
		if conn, err := net.DialTimeout("unix", path, time.Second); err == nil {
			_ = conn.Close()
			return nil, errors.Newf("another process listens on %s", path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	// The socket gets its mode in a directory that only this user can enter,
	// and moves to its path after that. At its path it is never open to others.
	dir, err := os.MkdirTemp(filepath.Dir(path), ".cnspec-")
	if err != nil {
		return nil, errors.Wrap(err, "failed to create the socket")
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", tmp)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create the socket")
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	if err = os.Chmod(tmp, 0o600); err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = listener.Close()
		return nil, errors.Wrap(err, "failed to create the socket")
	}
	return &ownerSocket{Listener: listener, path: path}, nil
}
