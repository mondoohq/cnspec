// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
)

func TestHTTPBundleResolver_IsApplicable(t *testing.T) {
	resolver := policy.NewHTTPBundleResolver(nil)

	assert.True(t, resolver.IsApplicable("http://example.com/policy.mql.yaml"))
	assert.True(t, resolver.IsApplicable("https://example.com/policy.mql.yaml"))
	assert.True(t, resolver.IsApplicable("https://raw.githubusercontent.com/org/repo/main/policy.mql.yaml"))
	assert.False(t, resolver.IsApplicable("s3://bucket/policy.mql.yaml"))
	assert.False(t, resolver.IsApplicable("/path/to/policy.mql.yaml"))
	assert.False(t, resolver.IsApplicable("relative/path.mql.yaml"))
	assert.False(t, resolver.IsApplicable(""))
}

func TestBundleFromHTTP(t *testing.T) {
	data, err := os.ReadFile("../examples/example.mql.yaml")
	require.NoError(t, err)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}))
	defer server.Close()

	loader := policy.NewBundleLoader(policy.NewHTTPBundleResolver(server.Client()))
	bundle, err := loader.BundleFromPaths(server.URL + "/example.mql.yaml")

	require.NoError(t, err)
	require.NotNil(t, bundle)
	assert.Len(t, bundle.Queries, 1)
	require.Len(t, bundle.Policies, 1)
	require.Len(t, bundle.Policies[0].Groups, 1)
	assert.Len(t, bundle.Policies[0].Groups[0].Checks, 3)
	assert.Len(t, bundle.Policies[0].Groups[0].Queries, 2)
}

func TestBundleFromHTTP_400Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	loader := policy.NewBundleLoader(policy.NewHTTPBundleResolver(server.Client()))
	bundle, err := loader.BundleFromPaths(server.URL + "/policy.mql.yaml")

	require.Error(t, err)
	assert.Nil(t, bundle)
	assert.Contains(t, err.Error(), "400 Bad Request")
	assert.Contains(t, err.Error(), "malformed")
}

func TestBundleFromHTTP_403Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()

	loader := policy.NewBundleLoader(policy.NewHTTPBundleResolver(server.Client()))
	bundle, err := loader.BundleFromPaths(server.URL + "/policy.mql.yaml")

	require.Error(t, err)
	assert.Nil(t, bundle)
	assert.Contains(t, err.Error(), "403 Forbidden")
	assert.Contains(t, err.Error(), "access denied")
}

func TestBundleFromHTTP_404Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	loader := policy.NewBundleLoader(policy.NewHTTPBundleResolver(server.Client()))
	bundle, err := loader.BundleFromPaths(server.URL + "/policy.mql.yaml")

	require.Error(t, err)
	assert.Nil(t, bundle)
	assert.Contains(t, err.Error(), "404 Not Found")
	assert.Contains(t, err.Error(), "resource not found")
}

func TestBundleFromHTTP_ServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	loader := policy.NewBundleLoader(policy.NewHTTPBundleResolver(server.Client()))
	bundle, err := loader.BundleFromPaths(server.URL + "/policy.mql.yaml")

	require.Error(t, err)
	assert.Nil(t, bundle)
	assert.Contains(t, err.Error(), "500")
}

func TestBundleFromMixedSources_HTTPAndLocal(t *testing.T) {
	data, err := os.ReadFile("../examples/directory/example1.mql.yaml")
	require.NoError(t, err)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}))
	defer server.Close()

	loader := policy.NewBundleLoader(
		policy.NewHTTPBundleResolver(server.Client()),
		policy.NewFileBundleResolver(),
	)
	bundle, err := loader.BundleFromPaths(
		server.URL+"/example1.mql.yaml",
		"../examples/directory/example2.mql.yaml",
	)

	require.NoError(t, err)
	require.NotNil(t, bundle)
	assert.Len(t, bundle.Policies, 2)
}

// The URL can carry credentials, and errors and logs are shown to others.
func TestBundleFromHTTP_ErrorsHaveNoCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
		case "/loop":
			http.Redirect(w, r, "/loop?sig=s3cret", http.StatusFound)
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "http://")
	closed := httptest.NewServer(nil)
	closed.Close()

	var logs bytes.Buffer
	defer func(l zerolog.Logger) { log.Logger = l }(log.Logger)
	log.Logger = zerolog.New(&logs)

	resolver := policy.NewHTTPBundleResolver(server.Client())
	_, err := resolver.Load(context.Background(), "http://user:s3cret@"+host+"/ok?sig=s3cret#s3cret")
	require.NoError(t, err)
	assert.Contains(t, logs.String(), "http://"+host+"/ok")
	assert.NotContains(t, logs.String(), "s3cret")

	for url, shown := range map[string]string{
		"http://user:s3cret@" + host + "/denied?sig=s3cret": "http://" + host + "/denied: access denied",
		"http://" + host + "/loop":                          "http://" + host + "/loop: stopped after 10 redirects",
		closed.URL + "/a?sig=s3cret":                        closed.URL + "/a: dial tcp",
		"http://user:s3cret/x@" + host + "/a":               "the URL is not valid",
	} {
		_, err := resolver.Load(context.Background(), url)
		assert.ErrorContains(t, err, shown)
		assert.NotContains(t, err.Error(), "s3cret")
		assert.NotContains(t, fmt.Sprintf("%+v", err), "s3cret")
	}
}

func TestBundleFromHTTP_TooLarge(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("#\n"), 5<<20+1))
	}))
	defer server.Close()

	_, err := policy.NewHTTPBundleResolver(server.Client()).Load(context.Background(), server.URL)
	assert.ErrorContains(t, err, "is larger than 10 MiB")
}
