// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testAPITimeout = 200 * time.Millisecond

// startAPIServer serves a handler that reads the body and then takes longer
// than the timeout, and returns a function that sends raw bytes to it.
func startAPIServer(t *testing.T) func(string) net.Conn {
	t.Helper()
	server := newAPIServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case <-r.Context().Done():
			w.WriteHeader(http.StatusInternalServerError)
		case <-time.After(3 * testAPITimeout):
		}
	}), testAPITimeout)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	return func(data string) net.Conn {
		conn, err := net.Dial("tcp", listener.Addr().String())
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.Close() })
		require.NoError(t, conn.SetDeadline(time.Now().Add(10*time.Second)))
		_, err = io.WriteString(conn, data)
		require.NoError(t, err)
		return conn
	}
}

func TestAPIServer_ClosesConnectionsThatSendNothingMore(t *testing.T) {
	send := startAPIServer(t)
	for name, data := range map[string]string{
		"headers": "POST / HTTP/1.1\r\nHost: x\r\n",
		"body":    "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 10\r\n\r\nab",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := io.ReadAll(send(data))
			assert.NoError(t, err, "the server should close the connection")
		})
	}
}

func TestAPIServer_LongRequestIsNotCanceled(t *testing.T) {
	send := startAPIServer(t)
	for name, data := range map[string]string{
		"with body":    "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 2\r\n\r\nab",
		"without body": "GET / HTTP/1.1\r\nHost: x\r\n\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			resp, err := http.ReadResponse(bufio.NewReader(send(data)), nil)
			require.NoError(t, err)
			assert.Equal(t, http.StatusOK, resp.StatusCode)
		})
	}
}
