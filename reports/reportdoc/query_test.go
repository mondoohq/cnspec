// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reportdoc

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
)

func TestQueryRefs(t *testing.T) {
	query := &policy.Mquery{Docs: &policy.MqueryDocs{Refs: []*policy.MqueryRef{
		{Title: "Archive", Url: "ftp://example.com/x"},
		{Title: "Guide", Url: "https://example.com/guide"},
		{Title: "Wiki", Url: "see the wiki"},
		{Title: "Empty"},
	}}}

	refs := QueryRefs(query)
	require.Len(t, refs, 1)
	assert.Equal(t, "https://example.com/guide", refs[0].Url)
	assert.Len(t, query.Docs.Refs, 4, "the query keeps its references")

	assert.Equal(t, "Archive: ftp://example.com/x\nGuide: https://example.com/guide\nWiki: see the wiki",
		QueryReferences(query), "text shows every reference")
}
