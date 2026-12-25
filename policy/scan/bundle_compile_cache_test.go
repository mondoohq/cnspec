// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
	"google.golang.org/protobuf/proto"
)

func testBundle(t *testing.T) *policy.Bundle {
	t.Helper()
	loader := policy.DefaultBundleLoader()
	bundle, err := loader.BundleFromPaths("./testdata/kubernetes-security.mql.yaml")
	require.NoError(t, err)
	return bundle
}

func testCompileConf(t *testing.T, schema resources.ResourcesSchema) policy.BundleCompileConf {
	t.Helper()
	return policy.BundleCompileConf{
		CompilerConfig: mqlc.NewConfig(schema, mql.DefaultFeatures),
		RemoveFailing:  true,
	}
}

func TestBundleCompileCache_ReusesResultForSameSchema(t *testing.T) {
	runtime := testutils.Local()
	bundle := testBundle(t)
	conf := testCompileConf(t, runtime.Schema())

	c := newBundleCompileCache()

	first, err := c.compile(context.Background(), bundle, conf)
	require.NoError(t, err)
	require.NotNil(t, first)

	second, err := c.compile(context.Background(), bundle, conf)
	require.NoError(t, err)
	require.NotNil(t, second)

	// The compiled code is reused, while mutable bundle values are isolated.
	assert.NotSame(t, first, second, "each caller gets its own map")
	assert.Equal(t, first.OwnerMrn, second.OwnerMrn)
	require.Equal(t, len(first.Queries), len(second.Queries))
	for mrn, q := range first.Queries {
		other, ok := second.Queries[mrn]
		require.True(t, ok, "query %s missing on reuse", mrn)
		assert.NotSame(t, q, other)
		assert.Equal(t, q.Mrn, other.Mrn)
	}
	require.Equal(t, len(first.Code), len(second.Code))
	for id, code := range first.Code {
		other, ok := second.Code[id]
		require.True(t, ok, "code %s missing on reuse", id)
		assert.Same(t, code, other)
	}
}

func TestBundleCompileCache_LeavesSourceBundleUntouched(t *testing.T) {
	runtime := testutils.Local()
	bundle := testBundle(t)
	conf := testCompileConf(t, runtime.Schema())

	before := bundle.CloneVT()

	_, err := newBundleCompileCache().compile(context.Background(), bundle, conf)
	require.NoError(t, err)

	assert.True(t, proto.Equal(before, bundle), "compiling must not change the source bundle")
}

func TestBundleCompileCache_CarriesCallerLibrary(t *testing.T) {
	runtime := testutils.Local()
	bundle := testBundle(t)

	c := newBundleCompileCache()

	confA := testCompileConf(t, runtime.Schema())
	libA := &fakeLibrary{}
	confA.Library = libA

	first, err := c.compile(context.Background(), bundle, confA)
	require.NoError(t, err)
	assert.Same(t, libA, first.Library)

	confB := testCompileConf(t, runtime.Schema())
	libB := &fakeLibrary{}
	confB.Library = libB

	second, err := c.compile(context.Background(), bundle, confB)
	require.NoError(t, err)
	assert.Same(t, libB, second.Library, "reused map must carry the caller's library")
	assert.Same(t, libA, first.Library, "the earlier map must keep its own library")
}

func TestBundleCompileCache_GivesEachCallerItsOwnMaps(t *testing.T) {
	runtime := testutils.Local()
	bundle := testBundle(t)
	conf := testCompileConf(t, runtime.Schema())

	c := newBundleCompileCache()

	first, err := c.compile(context.Background(), bundle, conf)
	require.NoError(t, err)
	second, err := c.compile(context.Background(), bundle, conf)
	require.NoError(t, err)

	// The policy hub inserts into these maps while a scan runs. Each caller
	// needs its own header, otherwise concurrent assets race.
	first.Queries["//test/query"] = &policy.Mquery{Mrn: "//test/query"}
	first.Policies["//test/policy"] = &policy.Policy{Mrn: "//test/policy"}
	first.Props["//test/prop"] = &policy.Property{Mrn: "//test/prop"}
	first.Frameworks["//test/framework"] = &policy.Framework{Mrn: "//test/framework"}
	first.RiskFactors["//test/risk"] = &policy.RiskFactor{Mrn: "//test/risk"}
	first.Code["//test/code"] = &llx.CodeBundle{}

	assert.NotContains(t, second.Queries, "//test/query")
	assert.NotContains(t, second.Policies, "//test/policy")
	assert.NotContains(t, second.Props, "//test/prop")
	assert.NotContains(t, second.Frameworks, "//test/framework")
	assert.NotContains(t, second.RiskFactors, "//test/risk")
	assert.NotContains(t, second.Code, "//test/code")

	// The cached entry must stay clean too.
	third, err := c.compile(context.Background(), bundle, conf)
	require.NoError(t, err)
	assert.NotContains(t, third.Queries, "//test/query")
}

func TestBundleCompileCache_ConcurrentAssetsDoNotRace(t *testing.T) {
	runtime := testutils.Local()
	bundle := testBundle(t)
	conf := testCompileConf(t, runtime.Schema())

	c := newBundleCompileCache()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			m, err := c.compile(context.Background(), bundle, conf)
			if err != nil {
				t.Error(err)
				return
			}
			// Mimic the inserts the policy hub does per asset.
			m.Queries["//test/query/"+strconv.Itoa(i)] = &policy.Mquery{}
			m.Policies["//test/policy/"+strconv.Itoa(i)] = &policy.Policy{}
		}(i)
	}
	wg.Wait()
}

func TestBundleCompileCache_RecompilesForNewBundle(t *testing.T) {
	runtime := testutils.Local()
	conf := testCompileConf(t, runtime.Schema())

	c := newBundleCompileCache()

	first, err := c.compile(context.Background(), testBundle(t), conf)
	require.NoError(t, err)

	// A different bundle object must not reuse the previous result.
	second, err := c.compile(context.Background(), testBundle(t), conf)
	require.NoError(t, err)

	require.NotEmpty(t, first.Queries)
	for mrn, q := range first.Queries {
		other, ok := second.Queries[mrn]
		require.True(t, ok)
		assert.NotSame(t, q, other, "a new bundle must be compiled again")
		break
	}
}

// fakeSchema wraps a schema and controls the state it reports.
type fakeSchema struct {
	resources.ResourcesSchema
	version uint64
	panics  bool
}

func (f *fakeSchema) SchemaVersion() (uintptr, uint64) { return 1, f.version }

func (f *fakeSchema) Lookup(resource string) *resources.ResourceInfo {
	if f.panics {
		panic("lookup failed")
	}
	return f.ResourcesSchema.Lookup(resource)
}

// unversionedSchema hides SchemaVersion from the wrapped schema.
type unversionedSchema struct{ resources.ResourcesSchema }

func TestBundleCompileCache_RecompilesWhenSchemaChanges(t *testing.T) {
	runtime := testutils.Local()
	schema := &fakeSchema{ResourcesSchema: runtime.Schema()}
	bundle := testBundle(t)
	c := newBundleCompileCache()

	_, err := c.compile(context.Background(), bundle, testCompileConf(t, schema))
	require.NoError(t, err)
	first := c.result
	_, err = c.compile(context.Background(), bundle, testCompileConf(t, schema))
	require.NoError(t, err)
	assert.Same(t, first, c.result, "the same schema state must reuse the result")

	// A changed schema with the same resources, e.g. a resource that gained
	// a field, must be compiled again.
	schema.version++
	_, err = c.compile(context.Background(), bundle, testCompileConf(t, schema))
	require.NoError(t, err)
	assert.NotSame(t, first, c.result, "a changed schema must be compiled again")
}

func TestBundleCompileCache_SkipsUnversionedSchema(t *testing.T) {
	runtime := testutils.Local()
	conf := testCompileConf(t, unversionedSchema{runtime.Schema()})
	bundle := testBundle(t)
	c := newBundleCompileCache()

	for range 2 {
		_, err := c.compile(context.Background(), bundle, conf)
		require.NoError(t, err)
	}
	assert.Nil(t, c.result, "an unversioned schema must not be cached")
}

func TestBundleCompileCache_PanicReleasesWaiters(t *testing.T) {
	runtime := testutils.Local()
	schema := &fakeSchema{ResourcesSchema: runtime.Schema(), panics: true}
	bundle := testBundle(t)
	c := newBundleCompileCache()

	assert.Panics(t, func() {
		_, _ = c.compile(context.Background(), bundle, testCompileConf(t, schema))
	})

	schema.panics = false
	res, err := c.compile(context.Background(), bundle, testCompileConf(t, schema))
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.Nil(t, c.result.Library, "the cache must not keep a caller's library")
}

type fakeLibrary struct{}

func (f *fakeLibrary) QueryExists(ctx context.Context, mrn string) (bool, error) {
	return false, nil
}

func (f *fakeLibrary) PolicyExists(ctx context.Context, mrn string) (bool, error) {
	return false, nil
}

func (f *fakeLibrary) GetQuery(ctx context.Context, mrn string) (*policy.Mquery, error) {
	return nil, nil
}
