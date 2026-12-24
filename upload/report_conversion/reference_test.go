// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package report_conversion

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewReference(t *testing.T) {
	ref := NewReference("Help", "https://example.com/rule")
	assert.Equal(t, "Help", ref.GetName())
	assert.Equal(t, "https://example.com/rule", ref.GetUrl())

	for _, link := range []string{"see the wiki", "ftp://example.com/x", "/docs/rule"} {
		ref := NewReference("Help", link)
		assert.Equal(t, link, ref.GetName())
		assert.Empty(t, ref.GetUrl())
	}
}
