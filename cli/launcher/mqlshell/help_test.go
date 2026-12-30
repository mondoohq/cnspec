// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package mqlshell

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql/providers-sdk/v1/mqlr/lrcore"
)

func TestHelp(t *testing.T) {
	res, err := lrcore.Resolve("testdata/shell.lr", os.ReadFile)
	require.NoError(t, err)
	schema, err := lrcore.Schema(res)
	require.NoError(t, err)

	all := Resources(schema)
	require.NotEmpty(t, all)
	names := []string{}
	for _, r := range all {
		names = append(names, r.Name)
	}
	assert.Contains(t, names, "packages")
	assert.IsIncreasing(t, names)

	h, ok := Resource(schema, "packages")
	require.True(t, ok)
	assert.Equal(t, "package", h.ListOf)
	var methods []string
	for _, m := range h.Methods {
		methods = append(methods, m.Name)
	}
	assert.Contains(t, methods, "where")
	assert.Contains(t, methods, "length")

	h, ok = Resource(schema, "packages.name")
	assert.False(t, ok, "name is no resource")
	_, ok = Resource(schema, "nosuch")
	assert.False(t, ok)
}
