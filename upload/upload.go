// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package upload

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"go.mondoo.com/mql/cli/config"
)

// uploadStallTimeout is how long an upload may go without moving a byte in
// either direction before it is given up. It limits the silence and not the
// total time, because a large scan database on a slow line takes long and is
// still making progress.
const uploadStallTimeout = 5 * time.Minute

// errStalled is what an upload that made no progress fails with. It wraps
// context.DeadlineExceeded, so ClassifyFailure reports a timeout.
var errStalled = fmt.Errorf("upload stalled: %w", context.DeadlineExceeded)

// Result carries the outcome of an upload attempt. BytesSent and Duration are
// populated even when err is non-nil, so a caller can tell a connection that
// never established (BytesSent == 0) from one that stalled mid-body
// (0 < BytesSent < ContentLength). The receiving end cannot make that
// distinction on its own — a stalled upload and one that never started look
// identical from there — which is why it is measured here.
type Result struct {
	// Response is nil when the request failed before a response was received.
	// The caller is responsible for closing its body.
	Response  *http.Response
	BytesSent int64
	Duration  time.Duration
}

// countingReader counts the bytes read out of it. http.Client reads the request
// body as it writes it to the wire, so the count is a lower bound on bytes that
// reached the network — good enough to classify a stall.
//
// The count is atomic because http.Client may read the body on a different
// goroutine than the one that returns from Do.
type countingReader struct {
	r io.Reader
	n atomic.Int64
	// progress is called for every read, if set.
	progress func()
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	if c.progress != nil {
		c.progress()
	}
	return n, err
}

// watchedBody is a response body whose reads count as progress. Closing it ends
// the watch.
type watchedBody struct {
	io.ReadCloser
	progress func()
	stop     func()
}

func (b *watchedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.progress()
	}
	return n, err
}

func (b *watchedBody) Close() error {
	defer b.stop()
	return b.ReadCloser.Close()
}

// UploadFile uploads a file to a pre-signed URL via HTTP PUT.
//
// The request uses the same proxy selection as other Mondoo Platform traffic;
// see newHTTPClient.
//
// It sets the provided headers and Content-Type to application/octet-stream.
// The caller is responsible for checking the response status code and closing
// the response body.
//
// The returned Result reports bytes sent and elapsed time on both the success
// and the error path — see Result.
//
// An upload that moves no data for uploadStallTimeout fails with a timeout, and
// an error of the request never contains the signed URL.
func UploadFile(ctx context.Context, url string, headers map[string]string, filePath string, contentType string) (Result, error) {
	return uploadFile(ctx, url, headers, filePath, contentType, uploadStallTimeout)
}

func uploadFile(ctx context.Context, url string, headers map[string]string, filePath string, contentType string, stallTimeout time.Duration) (Result, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return Result{}, err
	}
	defer file.Close()

	fileInfo, err := file.Stat()
	if err != nil {
		return Result{}, err
	}

	client, err := newHTTPClient()
	if err != nil {
		return Result{}, err
	}

	ctx, cancel := context.WithCancelCause(ctx)
	watchdog := time.AfterFunc(stallTimeout, func() { cancel(errStalled) })
	stop := func() {
		watchdog.Stop()
		cancel(nil)
	}
	progress := func() { watchdog.Reset(stallTimeout) }

	counter := &countingReader{r: file, progress: progress}
	req, err := http.NewRequestWithContext(ctx, "PUT", url, counter)
	if err != nil {
		stop()
		return Result{}, withoutURL(err)
	}

	for key, value := range headers {
		req.Header.Set(key, value)
	}

	// This assignment is REQUIRED — do not drop it or move it above the request
	// construction. net/http only infers ContentLength for *bytes.Buffer,
	// *bytes.Reader and *strings.Reader; for anything else it leaves the length
	// unset and falls back to chunked transfer encoding, which signed-URL
	// endpoints commonly reject. countingReader also masks the concrete body
	// type, so nothing downstream can recover the size on its own.
	req.ContentLength = fileInfo.Size()
	req.Header.Set("Content-Type", contentType)

	start := time.Now()
	resp, err := client.Do(req)
	// BytesSent/Duration are filled in on both paths on purpose.
	res := Result{Response: resp, BytesSent: counter.n.Load(), Duration: time.Since(start)}
	if err != nil {
		if context.Cause(ctx) == errStalled {
			err = errStalled
		}
		stop()
		return res, withoutURL(err)
	}
	// The caller still reads the response, so the watch goes on until it closes
	// the body.
	progress()
	resp.Body = &watchedBody{ReadCloser: resp.Body, progress: progress, stop: stop}
	return res, nil
}

// newHTTPClient builds the HTTP client used by UploadFile. Its transport
// routes through the proxy Mondoo Platform traffic uses, chosen by
// config.ProxyFunc: api_proxy (mondoo.yml, MONDOO_API_PROXY, --api-proxy)
// first, then HTTP(S)_PROXY with NO_PROXY, then the operating system's
// settings, else a direct connection.
func newHTTPClient() (*http.Client, error) {
	proxy, err := config.ProxyFunc()
	if err != nil {
		return nil, err
	}
	// Clone the default transport when possible so we inherit TLS settings,
	// timeouts, and connection-pool tuning. Guard the assertion: callers (or
	// tests) may have replaced http.DefaultTransport with a non-*http.Transport
	// wrapper, in which case we fall back to a fresh transport rather than
	// panicking.
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	tr.Proxy = proxy
	return &http.Client{Transport: tr}, nil
}
