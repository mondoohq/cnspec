// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testAPIToken = "0123456789abcdef0123456789abcdef"

func okHandler(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }

func writeToken(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestAPIAccess_NeedsSocketOrToken(t *testing.T) {
	_, err := apiAccess("", "")
	assert.ErrorIs(t, err, errNoAPIAccess)
	_, err = apiAccess("", filepath.Join(t.TempDir(), "absent"))
	assert.ErrorIs(t, err, os.ErrNotExist)
	for name, content := range map[string]string{"empty": "", "space": strings.Repeat(" ", 40), "short": testAPIToken[1:]} {
		t.Run(name, func(t *testing.T) {
			_, err := apiAccess("", writeToken(t, content))
			assert.ErrorContains(t, err, "too short")
		})
	}
}

func TestAPIAccess_ChecksTheToken(t *testing.T) {
	// With a socket and a token, the token is checked too.
	for name, socket := range map[string]string{"address": "", "socket": "api.sock"} {
		protect, err := apiAccess(socket, writeToken(t, testAPIToken+"\n"))
		require.NoError(t, err)
		handler := protect(http.HandlerFunc(okHandler))
		for header, want := range map[string]int{
			"":                             http.StatusUnauthorized,
			"Bearer":                       http.StatusUnauthorized,
			"Bearer ":                      http.StatusUnauthorized,
			testAPIToken:                   http.StatusUnauthorized,
			"Basic " + testAPIToken:        http.StatusUnauthorized,
			"Bearer " + testAPIToken[1:]:   http.StatusUnauthorized,
			"Bearer " + testAPIToken + "0": http.StatusUnauthorized,
			"Bearer " + testAPIToken:       http.StatusOK,
			"bearer " + testAPIToken:       http.StatusOK,
		} {
			t.Run(name+"/"+header, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "/Scan/Run", nil)
				if header != "" {
					req.Header.Set("Authorization", header)
				}
				res := httptest.NewRecorder()
				handler.ServeHTTP(res, req)
				assert.Equal(t, want, res.Code)
			})
		}
	}
}

func TestListenOwnerSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		_, err := listenOwnerSocket("api.sock")
		assert.ErrorContains(t, err, "not supported on Windows")
		return
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "api.sock")
	listener, err := listenOwnerSocket(path)
	require.NoError(t, err)
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	server := &http.Server{Handler: http.HandlerFunc(okHandler)}
	go func() { _ = server.Serve(listener) }()
	client := http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}}
	res, err := client.Get("http://api/")
	require.NoError(t, err)
	require.NoError(t, res.Body.Close())
	assert.Equal(t, http.StatusOK, res.StatusCode)

	_, err = listenOwnerSocket(path)
	assert.ErrorContains(t, err, "another process listens")

	require.NoError(t, server.Close())
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries, "neither the socket nor the temporary directory is left")
}

func TestListenOwnerSocket_ExistingPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix sockets only")
	}
	dir := t.TempDir()

	file := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(file, []byte("keep"), 0o600))
	_, err := listenOwnerSocket(file)
	assert.ErrorContains(t, err, "not a socket")
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, "keep", string(data))

	// The socket of a process that did not end cleanly.
	stale := filepath.Join(dir, "stale")
	left, err := net.Listen("unix", stale)
	require.NoError(t, err)
	left.(*net.UnixListener).SetUnlinkOnClose(false)
	require.NoError(t, left.Close())
	listener, err := listenOwnerSocket(stale)
	require.NoError(t, err)
	assert.NoError(t, listener.Close())
}
