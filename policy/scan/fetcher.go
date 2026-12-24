// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/cockroachdb/errors"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/mqlc"
)

type fetcher struct {
	mu    sync.Mutex
	cache map[string]*policy.Bundle
}

func newFetcher() *fetcher {
	return &fetcher{
		cache: map[string]*policy.Bundle{},
	}
}

func (f *fetcher) fetchBundles(ctx context.Context, conf mqlc.CompilerConfig, urls ...string) (*policy.Bundle, error) {
	res := &policy.Bundle{}

	for i := range urls {
		url := urls[i]

		f.mu.Lock()
		cur, ok := f.cache[url]
		f.mu.Unlock()

		if ok {
			if err := res.AddBundle(cur); err != nil {
				return nil, errors.Wrap(err, "failed to add cached bundle")
			}
			continue
		}

		cur, err := f.fetchBundle(ctx, url)
		if err != nil {
			return nil, err
		}
		cur.ConvertQuerypacks()

		// need to generate MRNs for everything
		if _, err := cur.CompileExt(ctx, policy.BundleCompileConf{
			CompilerConfig: conf,
			RemoveFailing:  true,
		}); err != nil {
			return nil, errors.Wrap(err, "failed to compile fetched bundle")
		}

		f.mu.Lock()
		f.cache[url] = cur
		f.mu.Unlock()

		if err = res.AddBundle(cur); err != nil {
			return nil, errors.Wrap(err, "failed to add fetched bundle")
		}
	}

	return res, nil
}

// fetchTimeout bounds the download of one bundle.
const fetchTimeout = 2 * time.Minute

func (f *fetcher) fetchBundle(ctx context.Context, url string) (*policy.Bundle, error) {
	return policy.NewHTTPBundleResolver(&http.Client{
		Timeout: fetchTimeout,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			r.URL.Opaque = r.URL.Path
			return nil
		},
	}).Load(ctx, url)
}
