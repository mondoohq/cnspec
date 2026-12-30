// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"
	"net/http"
	"time"

	"go.mondoo.com/mql"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
	"go.mondoo.com/ranger-rpc"
	"golang.org/x/sync/semaphore"
)

type ResolvedPolicyVersion string

const (
	V2Code ResolvedPolicyVersion = "v2"
)

var globalEmpty = &Empty{}

// Library is a subset of the DataLake focused on methods around policy and query existence
type Library interface {
	// QueryExists checks if the given MRN exists
	QueryExists(ctx context.Context, mrn string) (bool, error)
	// PolicyExists checks if the given MRN exists
	PolicyExists(ctx context.Context, mrn string) (bool, error)
	// GetQuery returns the query with the given MRN
	GetQuery(ctx context.Context, mrn string) (*Mquery, error)
}

type Services struct {
	PolicyHub
	PolicyResolver
}

// LocalServices is a bundle of all the services for handling policies.
// It has an optional upstream-handler embedded. If a local service does not
// yield results for a request, and the upstream handler is defined, it will
// be used instead.
type LocalServices struct {
	DataLake  DataLake
	Upstream  *Services
	Incognito bool
	Runtime   llx.Runtime
	// Strict is the fallback MQL strict mode (mql ADR 043) for policies that
	// declare none of their own. A policy that declares one always wins; this
	// only decides what an undeclared policy inherits.
	Strict      bool
	NowProvider func() time.Time

	// AssetExceptions are exception groups (IGNORED or DISABLE) to apply to an
	// asset's policy when it is resolved locally, keyed by asset MRN. They are
	// the exceptions read from config files (ADR-0006). With an upstream they
	// are never applied here: the upstream resolves, and decides what applies.
	AssetExceptions map[string][]*PolicyGroup
}

// NewLocalServices initializes a reasonably configured local services struct
func NewLocalServices(datalake DataLake, runtime llx.Runtime) *LocalServices {
	return &LocalServices{
		DataLake:    datalake,
		Upstream:    nil,
		Incognito:   false,
		Runtime:     runtime,
		NowProvider: time.Now,
	}
}

// NewRemoteServices initializes a services struct with a remote endpoint
func NewRemoteServices(addr string, auth []ranger.ClientPlugin, httpClient *http.Client) (*Services, error) {
	if httpClient == nil {
		httpClient = ranger.DefaultHttpClient()
	}

	// restrict parallel upstream connections to two connections
	httpClient.Transport = newMaxParallelConnTransport(httpClient.Transport, 2)

	policyHub, err := NewPolicyHubClient(addr, httpClient, auth...)
	if err != nil {
		return nil, err
	}

	var policyResolver PolicyResolver
	policyResolver, err = NewPolicyResolverClient(addr, httpClient, auth...)
	if err != nil {
		return nil, err
	}

	return &Services{
		PolicyHub:      policyHub,
		PolicyResolver: policyResolver,
	}, nil
}

func (l *LocalServices) Schema() resources.ResourcesSchema {
	return l.Runtime.Schema()
}

func (l *LocalServices) NewCompilerConfig() mqlc.CompilerConfig {
	conf := mqlc.NewConfig(l.Schema(), mql.DefaultFeatures)
	conf.Strict = l.Strict
	return conf
}

// maxParallelConnHTTPTransport restricts the parallel connections upstream.
type maxParallelConnHTTPTransport struct {
	transport     http.RoundTripper
	parallelConns *semaphore.Weighted
}

func (t *maxParallelConnHTTPTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	err := t.parallelConns.Acquire(r.Context(), 1)
	if err != nil {
		return nil, err
	}
	defer t.parallelConns.Release(1)
	return t.transport.RoundTrip(r)
}

func newMaxParallelConnTransport(transport http.RoundTripper, parallel int64) *maxParallelConnHTTPTransport {
	return &maxParallelConnHTTPTransport{
		transport:     transport,
		parallelConns: semaphore.NewWeighted(parallel),
	}
}

// NoStoreResults is an upstream resolver that does not receive results.
// The SQLite datalake wraps its upstream in it: results are written to the
// local scan data store, which is uploaded to the bucket in one file at the
// end of the scan.
type NoStoreResults struct {
	PolicyResolver
}

// UploadsResultsToBucket reports whether StoreResults keeps results in the
// local scan data store for the upload to the bucket, instead of sending them
// upstream in StoreResults requests. Those requests are what the per-result
// message size limit protects; a result in the scan data store only has to
// fit the upload (see executor MAX_SCAN_DATA_STORE_RESULT).
func (s *LocalServices) UploadsResultsToBucket() bool {
	if s.Upstream == nil || s.Incognito {
		return false
	}
	_, ok := s.Upstream.PolicyResolver.(*NoStoreResults)
	return ok
}

func (n *NoStoreResults) StoreResults(context.Context, *StoreResultsReq) (*Empty, error) {
	return globalEmpty, nil
}
