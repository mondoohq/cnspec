// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFetchBundle(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/bundle", http.StatusFound) })
	mux.HandleFunc("/bundle", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("queries: [{uid: a, mql: 1 == 1}]"))
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/loop", http.StatusFound) })
	mux.HandleFunc("/stall", func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	bundle, err := newFetcher().fetchBundle(context.Background(), srv.URL+"/moved")
	require.NoError(t, err)
	assert.Len(t, bundle.Queries, 1)

	// The deadline only keeps the test from running on when a download does not end.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err = newFetcher().fetchBundle(ctx, srv.URL+"/loop")
	assert.ErrorContains(t, err, "stopped after 10 redirects")

	ctx, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = newFetcher().fetchBundle(ctx, srv.URL+"/stall")
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 10*time.Second, "the download ends with the scan")
}
