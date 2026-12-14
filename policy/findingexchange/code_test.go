// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package findingexchange

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/types"
)

// Measured: the bundles below reproduce, chunk for chunk, what mqlc
// compiled for each query with the not yet released mql change that adds
// finding.exchange (compiled and dumped on 2026-12-14). Only the chunks the
// detection reads are kept; the pinned mql release has no finding.exchange
// schema to compile against. Cases marked Synthetic were not compiled.

func str(s string) *llx.Primitive { return llx.StringPrimitive(s) }

var fxType = string(types.Resource(ResourceName))

func construct(args ...*llx.Primitive) *llx.Chunk {
	return &llx.Chunk{Call: llx.Chunk_FUNCTION, Id: ResourceName, Function: &llx.Function{Type: fxType, Args: args}}
}

func expand(binding uint64, typ types.Type) *llx.Chunk {
	return &llx.Chunk{Call: llx.Chunk_FUNCTION, Id: "{}", Function: &llx.Function{Type: string(typ), Binding: binding}}
}

func bundle(blocks ...*llx.Block) *llx.CodeBundle {
	return &llx.CodeBundle{CodeV2: &llx.CodeV2{Blocks: blocks}}
}

func TestSourcesInCode(t *testing.T) {
	cases := map[string]struct {
		code *llx.CodeBundle
		want QuerySources
	}{
		// finding.exchange(source: "yara", ref: "r1", summary: "s")
		"top-level literal": {
			code: bundle(&llx.Block{Chunks: []*llx.Chunk{
				construct(str("source"), str("yara"), str("ref"), str("r1"), str("summary"), str("s")),
				expand(1<<32|1, types.Block),
			}}),
			want: QuerySources{Sources: map[string]bool{"yara": true}},
		},
		// ["a","b"] { finding.exchange(source: "YARA", ref: _, filePath: "/x") }
		"inside a block, mixed case": {
			code: bundle(
				&llx.Block{Chunks: []*llx.Chunk{
					{Call: llx.Chunk_PRIMITIVE, Primitive: llx.ArrayPrimitive([]*llx.Primitive{str("a"), str("b")}, types.String)},
					expand(1<<32|1, types.Array(types.Block)),
				}},
				&llx.Block{Chunks: []*llx.Chunk{
					{Call: llx.Chunk_PRIMITIVE, Primitive: &llx.Primitive{Type: string(types.String)}},
					construct(str("source"), str("YARA"), str("ref"), llx.RefPrimitiveV2(2<<32|1), str("filePath"), str("/x")),
					expand(2<<32|2, types.Block),
				}},
			),
			want: QuerySources{Sources: map[string]bool{"yara": true}},
		},
		// ["a"].map(finding.exchange(source: "yara", ref: _)): the list is
		// expanded per element, without a reference to each resource.
		"list of findings": {
			code: bundle(
				&llx.Block{Chunks: []*llx.Chunk{
					{Call: llx.Chunk_PRIMITIVE, Primitive: llx.ArrayPrimitive([]*llx.Primitive{str("a")}, types.String)},
					{Call: llx.Chunk_FUNCTION, Id: "map", Function: &llx.Function{Type: string(types.Array(types.Resource(ResourceName))), Binding: 1<<32 | 1}},
					expand(1<<32|2, types.Array(types.Block)),
				}},
				&llx.Block{Chunks: []*llx.Chunk{
					{Call: llx.Chunk_PRIMITIVE, Primitive: &llx.Primitive{Type: string(types.String)}},
					construct(str("source"), str("yara"), str("ref"), llx.RefPrimitiveV2(2<<32|1)),
				}},
			),
			want: QuerySources{Sources: map[string]bool{"yara": false}},
		},
		// s = "yara"; finding.exchange(source: s, ref: "r")
		"non-literal source": {
			code: bundle(&llx.Block{Chunks: []*llx.Chunk{
				{Call: llx.Chunk_PRIMITIVE, Primitive: str("yara")},
				{Call: llx.Chunk_PRIMITIVE, Primitive: llx.RefPrimitiveV2(1<<32 | 1)},
				construct(str("source"), llx.RefPrimitiveV2(1<<32|2), str("ref"), str("r")),
				expand(1<<32|3, types.Block),
			}}),
			want: QuerySources{Sources: map[string]bool{}, NonLiteral: true},
		},
		// Synthetic: no source argument at all (mql rejects it at run time).
		"missing source": {
			code: bundle(&llx.Block{Chunks: []*llx.Chunk{construct(str("ref"), str("r"))}}),
			want: QuerySources{Sources: map[string]bool{}, NonLiteral: true},
		},
		// Synthetic: two constructions of one source, one readable, one not.
		"one unreadable construction": {
			code: bundle(&llx.Block{Chunks: []*llx.Chunk{
				construct(str("source"), str("yara"), str("ref"), str("a")),
				expand(1<<32|1, types.Block),
				construct(str("source"), str("yara"), str("ref"), str("b")),
			}}),
			want: QuerySources{Sources: map[string]bool{"yara": false}},
		},
		// Synthetic: a query that reads other resources only.
		"no finding.exchange": {
			code: bundle(&llx.Block{Chunks: []*llx.Chunk{
				{Call: llx.Chunk_FUNCTION, Id: "users", Function: &llx.Function{Type: string(types.Resource("users"))}},
				// a field called finding.exchange of another type is not a construction
				{Call: llx.Chunk_FUNCTION, Id: ResourceName, Function: &llx.Function{Type: string(types.String)}},
			}}),
			want: QuerySources{Sources: map[string]bool{}},
		},
		"no code": {
			code: &llx.CodeBundle{},
			want: QuerySources{Sources: map[string]bool{}},
		},
	}
	for name, tc := range cases {
		got := SourcesInCode(tc.code)
		assert.Equal(t, tc.want, got, name)
		assert.Equal(t, len(tc.want.Sources) > 0 || tc.want.NonLiteral, got.Constructs(), name)
	}
}
