// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package internal

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/types"
)

// storingResolver records the results it is asked to store. Setting bucket
// makes it report that results go to the bucket with the scan data store.
type storingResolver struct {
	policy.PolicyResolver
	bucket bool
	stored map[string]bool
}

func (r *storingResolver) UploadsResultsToBucket() bool { return r.bucket }

func (r *storingResolver) StoreResults(_ context.Context, req *policy.StoreResultsReq) (*policy.Empty, error) {
	for id := range req.Data {
		r.stored[id] = true
	}
	return &policy.Empty{}, nil
}

// blockResult is a list of blocks of roughly the given size, the shape of a
// `list { fields }` query result.
func blockResult(codeID string, mb int) *llx.RawResult {
	items := make([]any, 0, mb*100)
	for range mb * 100 {
		items = append(items, map[string]any{"field": llx.StringData(strings.Repeat("a", 10000))})
	}
	return &llx.RawResult{CodeID: codeID, Data: &llx.RawData{Type: types.Array(types.Block), Value: items}}
}

func TestPolicyServiceCollectorResultSizeLimit(t *testing.T) {
	results := []*llx.RawResult{
		blockResult("small", 1),
		blockResult("10mb", 10),
		blockResult("25mb", 25),
	}

	t.Run("sent upstream: 6 MB request limit", func(t *testing.T) {
		r := &storingResolver{stored: map[string]bool{}}
		NewPolicyServiceCollector("asset", r).Sink(context.Background(), results, nil, nil, true)
		assert.Equal(t, map[string]bool{"small": true}, r.stored)
	})

	t.Run("uploaded to the bucket: 20 MB limit", func(t *testing.T) {
		r := &storingResolver{bucket: true, stored: map[string]bool{}}
		NewPolicyServiceCollector("asset", r).Sink(context.Background(), results, nil, nil, true)
		assert.Equal(t, map[string]bool{"small": true, "10mb": true}, r.stored)
	})
}
