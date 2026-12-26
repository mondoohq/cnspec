// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package upload

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The shape net/http actually produces for a failed signed PUT: the signature
// lives in the query string, so it must not survive redaction.
const signedURL = "https://storage.googleapis.com/mondoo-ingest/ingest/scans/sess-1?" +
	"X-Goog-Algorithm=GOOG4-RSA-SHA256&X-Goog-Credential=svc%40proj.iam.gserviceaccount.com" +
	"&X-Goog-Signature=8a1f3c9d2b7e4f60a1b2c3d4e5f60718293a4b5c6d7e8f90"

func TestRedactError_DropsSignedURL(t *testing.T) {
	err := &url.Error{Op: "Put", URL: signedURL, Err: context.DeadlineExceeded}

	got := RedactError(err)

	assert.NotContains(t, got, "X-Goog-Signature")
	assert.NotContains(t, got, "8a1f3c9d2b7e4f60")
	assert.NotContains(t, got, "storage.googleapis.com")
	// The diagnostically useful part survives.
	assert.Contains(t, got, "Put")
	assert.Contains(t, got, "context deadline exceeded")
}

func TestRedactError_StripsQueryFromEmbeddedURL(t *testing.T) {
	// Not a *url.Error — a URL formatted into the message by another layer.
	err := fmt.Errorf("upload to %s failed", signedURL)

	got := RedactError(err)

	assert.NotContains(t, got, "X-Goog-Signature")
	assert.Contains(t, got, "<redacted>")
	// The host/path is retained in this branch; only the credential-bearing
	// query is removed.
	assert.Contains(t, got, "storage.googleapis.com")
}

// TestRedactError_RedactsURLMidMessage guards signedURLQueryRe against being
// "hardened" with ^/$ anchors, which static analysis periodically suggests for
// unanchored hostname patterns. The URL is always mid-string in a real net/http
// error, so anchoring matches nothing and ships the signature verbatim. This
// exact string is what net/http produces for a failed PUT.
func TestRedactError_RedactsURLMidMessage(t *testing.T) {
	msg := `Put "` + signedURL + `": dial tcp 10.0.0.1:443: connect: connection refused`

	got := RedactError(errors.New(msg))

	require.NotContains(t, got, "X-Goog-Signature",
		"signature survived redaction — is signedURLQueryRe anchored?")
	require.NotContains(t, got, "8a1f3c9d2b7e4f60")
	assert.Contains(t, got, "<redacted>")
	// Surrounding diagnostic context is preserved.
	assert.Contains(t, got, "connection refused")
}

func TestRedactError_Truncates(t *testing.T) {
	got := RedactError(errors.New(strings.Repeat("a", redactedErrorMax*2)))

	assert.Len(t, got, redactedErrorMax+len("…"))
	assert.True(t, strings.HasSuffix(got, "…"))
}

func TestRedactError_PassesThroughPlainError(t *testing.T) {
	assert.Equal(t, "connection reset by peer", RedactError(errors.New("connection reset by peer")))
}

func TestRedactError_Nil(t *testing.T) {
	require.Equal(t, "", RedactError(nil))
}

func TestSummarizeErrorBody(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"code and message": {
			`<?xml version='1.0' encoding='UTF-8'?><Error><Code>SignatureDoesNotMatch</Code><Message>Access denied.</Message>` +
				`<StringToSign>GOOG4-RSA-SHA256 20261224T000000Z X-Goog-Credential=svc</StringToSign></Error>`,
			"SignatureDoesNotMatch: Access denied.",
		},
		"cut after the code": {"<Error><Code>SlowDown</Code><Message>Reduce yo", "SlowDown"},
		"page of a proxy": {
			`<p>Cannot reach <a href="/obj?X-Goog-Signature=8a1f">/obj?X-Goog-Date=1&amp;X-Goog-Signature=8a1f</a></p>`,
			`<p>Cannot reach <a href="/obj?<redacted>">/obj?<redacted></a></p>`,
		},
		"parameters without a URL": {"X-Amz-Signature: 8a1f rejected, sig=8a1f", "X-Amz-Signature: <redacted> rejected, sig=<redacted>"},
		"plain text":               {"upstream connect error", "upstream connect error"},
	} {
		assert.Equal(t, tc.want, SummarizeErrorBody(tc.body), name)
	}
}
