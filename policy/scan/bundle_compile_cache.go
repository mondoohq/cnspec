// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"reflect"
	"sync"

	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
)

// bundleCompileCache reuses the compiled form of a policy bundle across the
// assets of one scan.
//
// Bundle.CompileExt compiles every query in the bundle. The scanner calls it
// once per asset, so a scan of N assets compiles the same bundle N times. The
// result only depends on the bundle and on the resource schema, so a scan of
// assets that share a schema can compile once and reuse the result.
//
// The cache holds a single entry. Scans are normally homogeneous, and a scan
// that alternates between schemas still stays correct because a miss falls
// back to a full compile.
//
// Invariant: for a given bundle the cache must be the only caller of
// CompileExt. CompileExt mutates the bundle in place, it assigns MRNs,
// recomputes checksums and removes failing queries. The cache compiles a
// private copy once and then skips it, so another CompileExt call on the same
// bundle would mutate it a second time outside the cache.
type bundleCompileCache struct {
	mu          sync.Mutex
	compiling   bool
	compileDone chan struct{}
	bundle      *policy.Bundle
	key         schemaKey
	result      *policy.PolicyBundleMap
}

func newBundleCompileCache() *bundleCompileCache {
	return &bundleCompileCache{}
}

// versionedSchema is a schema that can tell one state of itself from another,
// as the providers' extensible schema does.
type versionedSchema interface {
	SchemaVersion() (object uintptr, version uint64)
}

// schemaKey identifies one state of a resource schema. It holds the schema
// itself, not its address, so another schema cannot take its place. The
// version changes whenever the schema's content is replaced, for example when
// a provider is loaded or a resource gains a field.
type schemaKey struct {
	schema  versionedSchema
	version uint64
}

// keyFor returns the key of the schema's current state. A schema that cannot
// say which state it is in is not cached.
func keyFor(schema resources.ResourcesSchema) (schemaKey, bool) {
	vs, ok := schema.(versionedSchema)
	if !ok || reflect.ValueOf(vs).Kind() != reflect.Pointer {
		return schemaKey{}, false
	}
	_, version := vs.SchemaVersion()
	return schemaKey{schema: vs, version: version}, true
}

// copyBundleMap copies a compiled bundle map and attaches the given library.
//
// Policies, frameworks, queries, properties, and risk factors are cloned
// because SetBundleMap stores them in the data lake and may replace computed
// filters on them. Sharing those values across assets would race. Compiled
// code is immutable after compilation and remains shared so the cache still
// avoids duplicating the expensive result.
func copyBundleMap(src *policy.PolicyBundleMap, library policy.Library) *policy.PolicyBundleMap {
	dst := &policy.PolicyBundleMap{
		OwnerMrn:    src.OwnerMrn,
		Library:     library,
		Policies:    make(map[string]*policy.Policy, len(src.Policies)),
		Frameworks:  make(map[string]*policy.Framework, len(src.Frameworks)),
		Queries:     make(map[string]*policy.Mquery, len(src.Queries)),
		Props:       make(map[string]*policy.Property, len(src.Props)),
		Code:        make(map[string]*llx.CodeBundle, len(src.Code)),
		RiskFactors: make(map[string]*policy.RiskFactor, len(src.RiskFactors)),
	}

	for k, v := range src.Policies {
		if v != nil {
			dst.Policies[k] = v.CloneVT()
		}
	}
	for k, v := range src.Frameworks {
		if v != nil {
			dst.Frameworks[k] = v.CloneVT()
		}
	}
	for k, v := range src.Queries {
		if v != nil {
			dst.Queries[k] = v.CloneVT()
		}
	}
	for k, v := range src.Props {
		if v != nil {
			dst.Props[k] = v.CloneVT()
		}
	}
	for k, v := range src.Code {
		dst.Code[k] = v
	}
	for k, v := range src.RiskFactors {
		if v != nil {
			dst.RiskFactors[k] = v.CloneVT()
		}
	}

	return dst
}

// compile returns the compiled form of the bundle. It reuses the previous
// result when the bundle and the schema are unchanged, otherwise it compiles
// and stores the result.
//
// Each caller gets its own map values and its own Library, so concurrent
// assets do not write into shared bundle state.
func (c *bundleCompileCache) compile(ctx context.Context, bundle *policy.Bundle, conf policy.BundleCompileConf) (*policy.PolicyBundleMap, error) {
	for {
		// The schema can change while waiting for another compile, so each
		// attempt reads its current state.
		key, ok := keyFor(conf.Schema)
		if !ok {
			return bundle.CloneVT().CompileExt(ctx, conf)
		}

		c.mu.Lock()
		if c.result != nil && c.bundle == bundle && c.key == key {
			res := c.result
			c.mu.Unlock()
			return copyBundleMap(res, conf.Library), nil
		}

		if c.compiling {
			done := c.compileDone
			c.mu.Unlock()
			select {
			case <-done:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}

		c.compiling = true
		c.compileDone = make(chan struct{})
		c.mu.Unlock()

		res, err := c.compileAndStore(ctx, bundle, conf, key)
		if err != nil {
			return nil, err
		}
		return copyBundleMap(res, conf.Library), nil
	}
}

// compileAndStore compiles a private copy of the bundle and stores the result.
// The in-flight state is released even if compiling panics, so waiting assets
// are not blocked by an asset whose panic was recovered.
func (c *bundleCompileCache) compileAndStore(ctx context.Context, bundle *policy.Bundle, conf policy.BundleCompileConf, key schemaKey) (res *policy.PolicyBundleMap, err error) {
	defer func() {
		c.mu.Lock()
		if err == nil && res != nil {
			c.bundle = bundle
			c.key = key
			c.result = res
		}
		c.compiling = false
		close(c.compileDone)
		c.compileDone = nil
		c.mu.Unlock()
	}()

	res, err = bundle.CloneVT().CompileExt(ctx, conf)
	if err == nil {
		// CompileExt attaches the first caller's data lake. Callers get their
		// own library from copyBundleMap, so the cache must not keep it alive.
		res.Library = nil
	}
	return res, err
}
