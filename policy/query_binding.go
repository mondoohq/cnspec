// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"cmp"
	"slices"

	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/utils/sortx"
	"google.golang.org/protobuf/proto"
)

// A code id covers the MQL of a query and the names and types of its
// properties, not their values: a value may be replaced after the query was
// compiled. So two checks that read
//
//	sshd.config.params["MaxAuthTries"] <= props.limit
//
// have one code id, also when one of them allows 4 and the other 10. Results,
// scores and datapoints are stored by code id and by the checksums in the
// code. With one code id both checks would run once, with one of the limits,
// and share its verdict.
//
// The builder therefore separates queries that share a code id and differ in
// the values of their properties. One group of equal values keeps the code id,
// every other group gets an id (and datapoint checksums) derived from the code
// id and the values. Queries without such a conflict keep the ids they have.

// bindingKey identifies the property values a query runs with. It is empty
// for a query without properties.
func bindingKey(query *Mquery, cache PropsCache) string {
	values := make(map[string]string, len(query.Props))
	for _, prop := range query.Props {
		name := prop.Mrn
		// the same lookup compileProps does
		if override, n, _ := cache.Get(prop.Mrn); override != nil {
			prop, name = override, n
		}
		value := prop.CodeId
		if value == "" {
			value = prop.Mql
		}
		values[name] = value
	}

	parts := make([]string, 0, 2*len(values))
	for _, name := range sortx.Keys(values) {
		parts = append(parts, name, values[name])
	}
	if len(parts) == 0 {
		return ""
	}
	return checksumStrings(parts...)
}

// separateBindings decides the final code id of every execution query that has
// properties. It runs once all properties are known, because the value of a
// property can come from any policy in the graph.
func (b *resolvedPolicyBuilder) separateBindings() {
	byCodeID := map[string][]*rpBuilderExecutionQueryNode{}
	for id, node := range b.nodes {
		if n, ok := node.(*rpBuilderExecutionQueryNode); ok && id != n.query.CodeId {
			byCodeID[n.query.CodeId] = append(byCodeID[n.query.CodeId], n)
		}
	}
	if len(byCodeID) == 0 {
		return
	}

	renamed := map[string]string{}
	for codeID, nodes := range byCodeID {
		// The order decides who keeps the code id, so it must not depend on
		// the order of the nodes map.
		slices.SortFunc(nodes, func(x, y *rpBuilderExecutionQueryNode) int {
			return cmp.Compare(x.query.Mrn, y.query.Mrn)
		})
		first := bindingKey(nodes[0].query, b.propsCache)
		for _, n := range nodes {
			delete(b.nodes, n.id)
			id := codeID
			if key := bindingKey(n.query, b.propsCache); key != first {
				id = checksumStrings(codeID, "props", key)
			}
			renamed[n.id] = id
			n.id = id
			if _, ok := b.nodes[id]; !ok {
				b.nodes[id] = n
			}
		}
	}

	final := func(id string) string {
		if res, ok := renamed[id]; ok {
			return res
		}
		return id
	}

	for from, targets := range b.reportsToEdges {
		id := final(from)
		if id == from {
			continue
		}
		delete(b.reportsToEdges, from)
		for _, to := range targets {
			if !slices.Contains(b.reportsToEdges[id], to) {
				b.reportsToEdges[id] = append(b.reportsToEdges[id], to)
			}
		}
	}
	for to, edges := range b.reportsFromEdges {
		seen := make(map[string]struct{}, len(edges))
		kept := edges[:0]
		for _, e := range edges {
			e.edge = final(e.edge)
			// as in addEdge, the first edge between two nodes counts
			if _, ok := seen[e.edge]; ok {
				continue
			}
			seen[e.edge] = struct{}{}
			kept = append(kept, e)
		}
		b.reportsFromEdges[to] = kept
	}

	for _, node := range b.nodes {
		switch n := node.(type) {
		case *rpBuilderGenericQueryNode:
			n.selectedCodeId = final(n.selectedCodeId)
		case *rpBuilderRiskFactorNode:
			ids := make([]string, 0, len(n.selectedCodeIds))
			for _, id := range n.selectedCodeIds {
				if id = final(id); !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
			n.selectedCodeIds = ids
		}
	}
	for _, refs := range b.riskDataQueryInfos {
		for i := range refs {
			refs[i].codeId = final(refs[i].codeId)
		}
	}
}

// boundQuery compiles to the code of its query under another code id.
type boundQuery struct {
	*Mquery
	id string
}

func (q boundQuery) Compile(props mqlc.PropsHandler, conf mqlc.CompilerConfig) (*llx.CodeBundle, error) {
	bundle, err := q.Mquery.Compile(props, conf)
	if err != nil || bundle.GetCodeV2() == nil {
		return bundle, err
	}
	return rebindCode(bundle, q.id), nil
}

// rebindCode returns a copy of the bundle with the given code id, in which all
// checksums are derived from that id. Everything that refers to a checksum is
// changed with it, so the copy runs and renders like the original, and none of
// its datapoints is shared with the original.
func rebindCode(bundle *llx.CodeBundle, id string) *llx.CodeBundle {
	res := proto.Clone(bundle).(*llx.CodeBundle)
	code := res.CodeV2
	code.Id = id

	derived := make(map[string]string, len(code.Checksums))
	for ref, checksum := range code.Checksums {
		if checksum == "" {
			continue
		}
		nu, ok := derived[checksum]
		if !ok {
			nu = checksumStrings(id, checksum)
			derived[checksum] = nu
		}
		code.Checksums[ref] = nu
	}
	rename := func(checksum string) string {
		if nu, ok := derived[checksum]; ok {
			return nu
		}
		return checksum
	}

	for _, assertion := range code.Assertions {
		renameAll(assertion.GetChecksums(), rename)
	}
	for _, assertion := range res.Assertions {
		renameAll(assertion.GetChecksums(), rename)
	}
	res.Assertions = renameKeys(res.Assertions, rename)
	res.AutoExpand = renameKeys(res.AutoExpand, rename)
	if res.Labels != nil {
		res.Labels.Labels = renameKeys(res.Labels.Labels, rename)
	}
	return res
}

func renameAll(list []string, rename func(string) string) {
	for i := range list {
		list[i] = rename(list[i])
	}
}

func renameKeys[V any](m map[string]V, rename func(string) string) map[string]V {
	if m == nil {
		return nil
	}
	res := make(map[string]V, len(m))
	for k, v := range m {
		res[rename(k)] = v
	}
	return res
}
