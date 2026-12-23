// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package nullentry

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCheck(t *testing.T) {
	type item struct {
		Tags  []string `yaml:"tags"`
		Items []*item  `json:"items,omitempty"`
		Next  *item
		inner []*item
	}
	assert.NoError(t, Check(&item{}))
	assert.NoError(t, Check((*item)(nil)))
	assert.NoError(t, Check(&item{Tags: []string{""}, Items: []*item{{}}, inner: []*item{nil}}))
	assert.EqualError(t, Check(&item{Items: []*item{{}, nil}}), "items[1] is null")
	assert.EqualError(t, Check(&item{Next: &item{Items: []*item{{Items: []*item{nil}}}}}), "next.items[0].items[0] is null")
}
