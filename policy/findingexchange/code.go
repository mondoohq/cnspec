// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package findingexchange

import (
	"strings"

	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/types"
)

// QuerySources describes how one compiled query constructs finding.exchange.
type QuerySources struct {
	// Sources are the literal source arguments, lowercased. The value is true
	// when every construction with that source is readable: its result keeps
	// a reference to the resource (see Readable).
	Sources map[string]bool
	// NonLiteral is set when a construction's source is not a literal (a
	// variable, a field, a computed string) or is missing. Such a query
	// observes no source: nothing can be closed on its account. Its findings
	// are still converted when readable.
	NonLiteral bool
}

// Constructs reports whether the query constructs finding.exchange at all.
func (q QuerySources) Constructs() bool {
	return len(q.Sources) > 0 || q.NonLiteral
}

// SourcesInCode reads which finding sources a compiled query states
// findings for. The rule works on the compiled code, never on query text: a
// chunk that calls the finding.exchange resource with a string-literal
// `source` argument states findings for that source.
//
// A construction is readable when its result carries a reference to the
// resource, so the scan can read every field of it afterwards whatever the
// query's block lists. The compiler gives a single resource value a block
// (the resource's default fields, or the block the query wrote) whose
// result keeps the resource reference: that is a `{}` chunk bound directly
// to the construction. A list of findings (`.map(finding.exchange(...))`, a
// field of type []finding.exchange) is expanded per element without that
// reference, so its findings cannot be read; a literal source constructed
// that way is reported as not readable, which makes the source incomplete.
func SourcesInCode(bundle *llx.CodeBundle) QuerySources {
	res := QuerySources{Sources: map[string]bool{}}
	code := bundle.GetCodeV2()
	if code == nil {
		return res
	}
	resourceType := string(types.Resource(ResourceName))
	for bi, block := range code.Blocks {
		for ci, chunk := range block.Chunks {
			if chunk.Call != llx.Chunk_FUNCTION || chunk.Id != ResourceName || chunk.Function == nil ||
				chunk.Function.Type != resourceType {
				continue
			}
			ref := uint64(bi+1)<<32 | uint64(ci+1)
			readable := boundBySingleBlock(block, ref)
			source, ok := literalSource(chunk.Function.Args)
			if !ok {
				res.NonLiteral = true
				continue
			}
			if prev, seen := res.Sources[source]; seen {
				readable = readable && prev
			}
			res.Sources[source] = readable
		}
	}
	return res
}

// literalSource returns the lowercased literal value of the `source`
// argument. Arguments come as name/value pairs.
func literalSource(args []*llx.Primitive) (string, bool) {
	for i := 0; i+1 < len(args); i += 2 {
		name := args[i]
		if types.Type(name.Type) != types.String || string(name.Value) != "source" {
			continue
		}
		val := args[i+1]
		if types.Type(val.Type) != types.String {
			return "", false
		}
		s := strings.ToLower(strings.TrimSpace(string(val.Value)))
		return s, s != ""
	}
	return "", false
}

// boundBySingleBlock reports whether a `{}` chunk of a single block (not a
// list of blocks) is bound to ref in the same block.
func boundBySingleBlock(block *llx.Block, ref uint64) bool {
	for _, c := range block.Chunks {
		if c.Call == llx.Chunk_FUNCTION && c.Id == "{}" && c.Function != nil &&
			c.Function.Binding == ref && types.Type(c.Function.Type) == types.Block {
			return true
		}
	}
	return false
}
