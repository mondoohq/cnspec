// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package weburl

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIs(t *testing.T) {
	for _, s := range []string{"https://example.com/a?b=c#d", "http://example.com", "HTTPS://example.com"} {
		assert.True(t, Is(s), s)
	}
	for _, s := range []string{"", "see the wiki", "example.com/a", "/a/b", "https://", "ftp://example.com/x", "file:///etc/hosts", "https://a.example\nhttps://b.example"} {
		assert.False(t, Is(s), s)
	}
}
