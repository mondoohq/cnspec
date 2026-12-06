// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package mqlshell

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/mqlc"
)

func TestComplete(t *testing.T) {
	conf := mqlc.NewConfig(testSchema(t), mql.DefaultFeatures)
	texts := func(q string) []string {
		var out []string
		for _, s := range CompleteWith(conf, q) {
			out = append(out, s.Text)
		}
		return out
	}
	assert.Equal(t, []string{"package", "packages"}, texts("pack"))
	assert.Contains(t, texts("packages."), "where")
	assert.Equal(t, []string{"name"}, texts("packages { na"))
	assert.Equal(t, []string{"name", "shell"}, texts("users.where("), "the element's fields")
	assert.Equal(t, []string{"shell"}, texts(`users.where(name == "(x" && sh`))
	assert.Empty(t, texts(""))
	assert.Equal(t, "na", PartialWord("packages { na"))
}
