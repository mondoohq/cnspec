// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package findingexchange

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/types"
)

func fxRef(id string) *llx.RawData {
	return &llx.RawData{Type: types.Resource(ResourceName), Value: &llx.MockResource{Name: ResourceName, ID: id}}
}

// Measured: the shapes follow the results the not yet released mql change
// that adds finding.exchange produced for the queries in code_test.go
// (executed on 2026-12-14): a single finding is a block whose "_" key holds
// the resource, a list of blocks holds one such block per element.

func TestInspectResult_SingleBlock(t *testing.T) {
	raw := &llx.RawData{Type: types.Block, Value: map[string]any{
		"_":        fxRef("4:yara/2:r1/bb5e51b2fdd5f500"),
		"checksum": &llx.RawData{Type: types.String, Value: "yara"},
		"__t":      llx.BoolTrue,
	}}
	var ids []string
	failed := InspectResult(raw, func(id string) { ids = append(ids, id) })
	assert.False(t, failed)
	assert.Equal(t, []string{"4:yara/2:r1/bb5e51b2fdd5f500"}, ids)
}

func TestInspectResult_ListOfBlocks(t *testing.T) {
	block := func(id string) map[string]any {
		return map[string]any{"inner": &llx.RawData{Type: types.Block, Value: map[string]any{"_": fxRef(id)}}}
	}
	raw := &llx.RawData{Type: types.Array(types.Block), Value: []any{block("a"), block("b")}}
	var ids []string
	assert.False(t, InspectResult(raw, func(id string) { ids = append(ids, id) }))
	assert.Equal(t, []string{"a", "b"}, ids)
}

func TestInspectResult_Errors(t *testing.T) {
	// Synthetic: an error anywhere in the result counts, nested ones too —
	// storage would keep only an empty value in their place.
	assert.True(t, InspectResult(&llx.RawData{Error: errors.New("boom")}, func(string) {}), "top level")

	nested := &llx.RawData{Type: types.Array(types.Block), Value: []any{
		map[string]any{"_": fxRef("a")},
		map[string]any{"field": &llx.RawData{Type: types.String, Error: errors.New("denied")}},
	}}
	var ids []string
	assert.True(t, InspectResult(nested, func(id string) { ids = append(ids, id) }), "nested in a block")
	assert.Equal(t, []string{"a"}, ids, "the findings next to the error are still found")

	deep := &llx.RawData{Type: types.Block, Value: map[string]any{
		"list": &llx.RawData{Type: types.Array(types.Block), Value: []any{
			&llx.RawData{Type: types.Block, Error: errors.New("partial")},
		}},
	}}
	assert.True(t, InspectResult(deep, func(string) {}), "two levels down")

	assert.False(t, InspectResult(nil, func(string) {}))
	assert.False(t, InspectResult(&llx.RawData{Type: types.Array(types.Block), Value: []any{}}, func(string) {}),
		"an empty list is a clean answer with no findings")
}

func TestInspectResult_OtherResources(t *testing.T) {
	// Synthetic: other resources are not findings.
	raw := &llx.RawData{Type: types.Block, Value: map[string]any{
		"_": &llx.RawData{Type: types.Resource("file"), Value: &llx.MockResource{Name: "file", ID: "/etc/passwd"}},
	}}
	called := false
	assert.False(t, InspectResult(raw, func(string) { called = true }))
	assert.False(t, called)
}
