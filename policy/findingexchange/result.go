// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package findingexchange

import (
	"sort"

	"go.mondoo.com/mql/llx"
)

// InspectResult walks one raw query result as the executor produced it,
// before it is converted for storage, and calls found with the id of every
// finding.exchange resource it references, in the order the result holds
// them. It returns whether any value inside the result carries an error,
// nested ones included: storage keeps only the data of a block, so a failed
// field reads back as an empty value, and only the raw result still shows
// the failure.
func InspectResult(raw *llx.RawData, found func(id string)) (hasError bool) {
	return walk(raw, found)
}

func walk(v any, found func(string)) bool {
	switch x := v.(type) {
	case nil:
		return false
	case *llx.RawData:
		if x == nil {
			return false
		}
		failed := x.Error != nil
		return walk(x.Value, found) || failed
	case llx.Resource:
		if x.MqlName() == ResourceName {
			found(x.MqlID())
		}
		return false
	case map[string]any:
		// The keys of a block are checksums; the resource reference sits
		// under "_". Sorted, so nested references are found in the same order
		// on every run.
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		failed := false
		for _, k := range keys {
			if walk(x[k], found) {
				failed = true
			}
		}
		return failed
	case []any:
		failed := false
		for _, e := range x {
			if walk(e, found) {
				failed = true
			}
		}
		return failed
	case error:
		return x != nil
	}
	return false
}
