// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package forms

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTitle(t *testing.T) {
	cs := Catalog(Embedded())
	by := func(name string) Connector {
		c, err := Lookup(cs, name)
		require.NoError(t, err)
		return c
	}
	assert.Equal(t, "Kubernetes", by("k8s").Title())
	assert.Equal(t, "SSH", by("ssh").Title())
	assert.Equal(t, "AWS", by("aws").Title()) // from "an AWS account"
}

// The start screen and the agent's search rank alike: an exact name
// first, a scattered subsequence still found.
func TestSearch(t *testing.T) {
	cs := Catalog(Embedded())
	got := Search(cs, "k8s", nil, nil)
	require.NotEmpty(t, got)
	assert.Equal(t, "k8s", cs[got[0]].Name)
	got = Search(cs, "kube", nil, nil)
	require.NotEmpty(t, got)
	assert.Equal(t, "k8s", cs[got[0]].Name)
	got = Search(cs, "gwsp", nil, nil)
	require.NotEmpty(t, got)
	assert.Equal(t, "google-workspace", cs[got[0]].Name)
	assert.Empty(t, Search(cs, "zzzz-nothing", nil, nil))
	assert.Nil(t, Search(cs, " ", nil, nil))
}
