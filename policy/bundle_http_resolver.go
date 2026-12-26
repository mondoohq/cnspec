// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cockroachdb/errors"
	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec"
)

const maxBundleSize = 10 << 20 // 10 MiB

// HTTPDoer is an interface for making HTTP requests. It is implemented by
// *http.Client and can be replaced in tests.
type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

type httpBundleResolver struct {
	client HTTPDoer
}

func defaultHTTPBundleResolver() *httpBundleResolver {
	return &httpBundleResolver{}
}

// NewHTTPBundleResolver creates an HTTP bundle resolver with the provided HTTP
// client. This is useful for testing with httptest.NewServer.
func NewHTTPBundleResolver(client HTTPDoer) *httpBundleResolver {
	return &httpBundleResolver{client: client}
}

func (r *httpBundleResolver) IsApplicable(path string) bool {
	return strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://")
}

func (r *httpBundleResolver) Load(ctx context.Context, path string) (*Bundle, error) {
	client := r.client
	if client == nil {
		client = &http.Client{
			Timeout: 30 * time.Second,
		}
	}

	req, err := http.NewRequestWithContext(ctx, "GET", path, nil)
	if err != nil {
		// The error repeats parts of the URL.
		return nil, errors.New("failed to create request for policy bundle: the URL is not valid")
	}
	name := displayURL(req.URL)

	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; cnspec/"+cnspec.Version+"; +http://www.mondoo.com)")

	resp, err := client.Do(req)
	if err != nil {
		// A *url.Error starts with the full URL.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, errors.Wrap(err, "failed to fetch policy bundle from "+name)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, httpError(name, resp.StatusCode, resp.Status)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBundleSize+1))
	if err != nil {
		return nil, errors.Wrap(err, "failed to read policy bundle response from "+name)
	}
	if len(data) > maxBundleSize {
		return nil, errors.Newf("the policy bundle from %s is larger than %d MiB", name, maxBundleSize>>20)
	}

	log.Debug().Str("url", name).Msg("http>loaded bundle file from URL")
	return BundleFromYAML(data)
}

// displayURL renders a URL for errors and logs. It leaves out the user, the query
// string and the fragment, which can hold credentials.
func displayURL(u *url.URL) string {
	shown := *u
	shown.User, shown.RawQuery, shown.ForceQuery, shown.Fragment, shown.RawFragment = nil, "", false, "", ""
	return shown.String()
}

func httpError(url string, statusCode int, status string) error {
	switch statusCode {
	case http.StatusBadRequest:
		return errors.Newf("failed to fetch policy bundle from %s: the server indicated the request was malformed (HTTP 400 Bad Request)", url)
	case http.StatusForbidden:
		return errors.Newf("failed to fetch policy bundle from %s: access denied, ensure the URL is correct and publicly accessible or that valid credentials are provided (HTTP 403 Forbidden)", url)
	case http.StatusNotFound:
		return errors.Newf("failed to fetch policy bundle from %s: resource not found (HTTP 404 Not Found)", url)
	default:
		return errors.Newf("failed to fetch policy bundle from %s: %s", url, status)
	}
}
