// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import "go.mondoo.com/cnspec/cli/launcher/forms"

// search returns the entries matching query, best first (forms.Search);
// ties keep featured connectors first, then catalog order.
func search(entries []entry, query string) []int {
	cs := make([]forms.Connector, len(entries))
	for i, e := range entries {
		cs[i] = e.Connector
	}
	extra := func(i int) []string {
		if r := entries[i].rank; r >= 0 {
			return []string{featured[r].title}
		}
		return nil
	}
	return forms.Search(cs, query, extra, func(a, b int) int { return featuredFirst(entries[a], entries[b]) })
}

// featuredFirst orders featured entries before the rest, in featured order.
func featuredFirst(a, b entry) int {
	switch {
	case a.rank >= 0 && b.rank >= 0:
		return a.rank - b.rank
	case a.rank >= 0:
		return -1
	case b.rank >= 0:
		return 1
	}
	return 0
}
