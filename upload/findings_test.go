// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package upload

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
	"google.golang.org/protobuf/encoding/protojson"
)

// fakeResolver stands in for *policy.PolicyResolverClient. It hands out the test
// server URL and records the completion call.
type fakeResolver struct {
	uploadURL        string
	sessionID        string
	getCalls         int
	completedSession string
	completedScope   string
}

func (f *fakeResolver) GetUploadURL(_ context.Context, in *policy.GetUploadURLReq) (*policy.GetUploadURLResp, error) {
	f.getCalls++
	// The findings upload must request the third-party-findings kind.
	if in.Kind != policy.UploadURLKind_UPLOAD_URL_KIND_THIRD_PARTY_FINDINGS {
		return nil, assert.AnError
	}
	return &policy.GetUploadURLResp{
		UploadSessionId: f.sessionID,
		UploadUrl: &policy.UploadURL{
			Url:     f.uploadURL,
			Headers: map[string]string{"x-test": "1"},
		},
	}, nil
}

func (f *fakeResolver) ReportUploadCompleted(_ context.Context, in *policy.ReportUploadCompletedReq) (*policy.Empty, error) {
	f.completedSession = in.UploadSessionId
	f.completedScope = in.ScopeMrn
	return &policy.Empty{}, nil
}

func TestDoUpload(t *testing.T) {
	var (
		gotBody   []byte
		gotMethod string
		gotCType  string
		gotHeader string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotCType = r.Header.Get("Content-Type")
		gotHeader = r.Header.Get("x-test")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	resolver := &fakeResolver{uploadURL: srv.URL, sessionID: "sess-123"}

	docs := fex.FexToDocuments([]*fex.FindingExchange{
		{Id: "f1", Summary: "SQL injection", Status: fex.Status_STATUS_AFFECTED, Source: &fex.Source{Name: "xgrep"}},
	})
	req := &fex.FindingsUploadRequest{
		Findings:     docs,
		Source:       "xgrep",
		CreateAssets: true,
		SpaceMrn:     "//captain.api.mondoo.app/spaces/test",
	}
	data, err := protojson.Marshal(req)
	require.NoError(t, err)

	err = doUpload(context.Background(), resolver, srv.Client(), policy.UploadURLKind_UPLOAD_URL_KIND_THIRD_PARTY_FINDINGS, "application/json", data, req.SpaceMrn)
	require.NoError(t, err)

	// The signed-URL PUT carried the protojson request, content type, and the
	// resolver-provided header.
	assert.Equal(t, http.MethodPut, gotMethod)
	assert.Equal(t, "application/json", gotCType)
	assert.Equal(t, "1", gotHeader)

	var roundtrip fex.FindingsUploadRequest
	require.NoError(t, protojson.Unmarshal(gotBody, &roundtrip))
	assert.Equal(t, "xgrep", roundtrip.Source)
	assert.True(t, roundtrip.CreateAssets)
	require.Len(t, roundtrip.Findings, 1)
	assert.Equal(t, "f1", roundtrip.Findings[0].GetFex().GetId())

	// Completion was signaled for the session whose PUT succeeded.
	assert.Equal(t, 1, resolver.getCalls)
	assert.Equal(t, "sess-123", resolver.completedSession)
	assert.Equal(t, req.SpaceMrn, resolver.completedScope)
}

func TestDoUploadErrorHasNoSignature(t *testing.T) {
	// The context ends after the first attempt, so the test does not wait for
	// the retries.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := &http.Client{Transport: roundTripper(func(*http.Request) (*http.Response, error) {
		cancel()
		return nil, assert.AnError
	})}
	resolver := &fakeResolver{uploadURL: "https://storage.example.com/o?X-Goog-Signature=abc", sessionID: "s"}
	err := doUpload(ctx, resolver, client, policy.UploadURLKind_UPLOAD_URL_KIND_THIRD_PARTY_FINDINGS, "application/json", []byte("{}"), "scope")
	require.ErrorContains(t, err, assert.AnError.Error())
	assert.NotContains(t, err.Error(), "Signature")

	resolver.uploadURL = "https://storage.example.com/%zz?X-Goog-Signature=abc"
	err = doUpload(context.Background(), resolver, client, policy.UploadURLKind_UPLOAD_URL_KIND_THIRD_PARTY_FINDINGS, "application/json", []byte("{}"), "scope")
	require.ErrorContains(t, err, "invalid URL escape")
	assert.NotContains(t, err.Error(), "Signature")
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFindingsUploadRequest(t *testing.T) {
	docs := []*fex.FindingDocument{{}}

	full := findingsUploadRequest(Opts{}, docs, "src", "//space")
	assert.NotNil(t, full.ImportStartedAt, "a full pull carries the close cursor")
	assert.Empty(t, full.CompleteKinds, "no kinds listed: the platform closes every kind")

	kinds := []fex.FindingKind{fex.FindingKind_FINDING_KIND_FINDING}
	one := findingsUploadRequest(Opts{CompleteKinds: kinds}, docs, "src", "//space")
	assert.NotNil(t, one.ImportStartedAt)
	assert.Equal(t, kinds, one.CompleteKinds)

	delta := findingsUploadRequest(Opts{Delta: true, CompleteKinds: kinds}, docs, "src", "//space")
	assert.Nil(t, delta.ImportStartedAt, "a delta closes nothing")

	// The field reaches the wire under the name the platform reads.
	data, err := protojson.Marshal(one)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"completeKinds":["FINDING_KIND_FINDING"]`)
}

// A full pull that found nothing is still uploaded when it names what it
// scanned, and carries those components; with findings, or as a delta, the
// components are left out.
func TestFindingsUploadRequestScannedComponents(t *testing.T) {
	repo := []*fex.Component{{Id: "github.com/acme/app"}}
	kinds := []fex.FindingKind{fex.FindingKind_FINDING_KIND_FINDING}

	empty := Opts{CompleteKinds: kinds, ScannedComponents: repo}
	assert.True(t, hasUploadContent(empty, nil), "an empty full pull with scanned components is uploaded")
	req := findingsUploadRequest(empty, nil, "src", "//space")
	assert.NotNil(t, req.ImportStartedAt)
	require.Len(t, req.ScannedComponents, 1)
	assert.Equal(t, "github.com/acme/app", req.ScannedComponents[0].GetId())
	data, err := protojson.Marshal(req)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"scannedComponents":[{"id":"github.com/acme/app"}]`)

	assert.False(t, hasUploadContent(Opts{}, nil), "nothing found and nothing named: no upload")

	withFindings := findingsUploadRequest(empty, []*fex.FindingDocument{{}}, "src", "//space")
	assert.Empty(t, withFindings.ScannedComponents, "findings already name their assets")

	delta := Opts{Delta: true, ScannedComponents: repo}
	assert.False(t, hasUploadContent(delta, nil), "a delta closes nothing, so an empty one is not uploaded")
	assert.Empty(t, findingsUploadRequest(delta, nil, "src", "//space").ScannedComponents)
}

// kindResolver records the kind requested and accepts any kind, so the generic
// upload path (doUpload with an arbitrary kind) can be exercised.
type kindResolver struct {
	uploadURL string
	gotKind   policy.UploadURLKind
}

func (r *kindResolver) GetUploadURL(_ context.Context, in *policy.GetUploadURLReq) (*policy.GetUploadURLResp, error) {
	r.gotKind = in.Kind
	return &policy.GetUploadURLResp{
		UploadSessionId: "sess-ci",
		UploadUrl:       &policy.UploadURL{Url: r.uploadURL},
	}, nil
}

func (r *kindResolver) ReportUploadCompleted(_ context.Context, _ *policy.ReportUploadCompletedReq) (*policy.Empty, error) {
	return &policy.Empty{}, nil
}

// doUpload carries an arbitrary kind and content type through to the signed-URL
// PUT — the generic path UploadArtifact uses for a code-intelligence snapshot.
func TestDoUploadArbitraryKind(t *testing.T) {
	var gotCType string
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCType = r.Header.Get("Content-Type")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	resolver := &kindResolver{uploadURL: srv.URL}
	payload := []byte("\x00\x01binary-snapshot")

	err := doUpload(context.Background(), resolver, srv.Client(),
		policy.UploadURLKind_UPLOAD_URL_KIND_CODE_INTELLIGENCE_V0, "application/octet-stream",
		payload, "//captain.api.mondoo.app/spaces/test")
	require.NoError(t, err)

	assert.Equal(t, policy.UploadURLKind_UPLOAD_URL_KIND_CODE_INTELLIGENCE_V0, resolver.gotKind)
	assert.Equal(t, "application/octet-stream", gotCType)
	assert.Equal(t, payload, gotBody)
}

func TestResolverHTTPClient(t *testing.T) {
	// nil falls back to a non-nil default client.
	assert.NotNil(t, resolverHTTPClient(nil))

	// a supplied client is used as-is.
	custom := &http.Client{}
	assert.Same(t, custom, resolverHTTPClient(custom))
}

func TestPutHTTPClient(t *testing.T) {
	t.Run("nil builds a default client with the upload timeout", func(t *testing.T) {
		c, err := putHTTPClient(nil)
		require.NoError(t, err)
		require.NotNil(t, c)
		assert.Equal(t, findingsUploadTimeout, c.Timeout)
	})

	t.Run("client without a timeout is cloned, caller left untouched", func(t *testing.T) {
		caller := &http.Client{Transport: http.DefaultTransport}
		c, err := putHTTPClient(caller)
		require.NoError(t, err)
		// A copy is returned with the upload timeout set...
		assert.NotSame(t, caller, c)
		assert.Equal(t, findingsUploadTimeout, c.Timeout)
		// ...and the same transport is preserved (so instrumentation survives).
		assert.Same(t, caller.Transport, c.Transport)
		// ...while the caller's client is unchanged.
		assert.Equal(t, time.Duration(0), caller.Timeout)
	})

	t.Run("client with its own timeout is used as-is", func(t *testing.T) {
		caller := &http.Client{Timeout: 30 * time.Second}
		c, err := putHTTPClient(caller)
		require.NoError(t, err)
		assert.Same(t, caller, c)
		assert.Equal(t, 30*time.Second, c.Timeout)
	})
}
