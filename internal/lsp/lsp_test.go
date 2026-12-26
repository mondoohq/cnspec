// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package lsp

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql/llx"
)

// Changes that come in during a validation cause one more validation, not one
// each.
func TestRunValidation_OneAtATime(t *testing.T) {
	handler := NewMQLHandler()
	var runs atomic.Int32
	handler.runValidation("file:///a", func() {
		if runs.Add(1) == 1 {
			for range 10 {
				handler.runValidation("file:///a", func() { t.Error("a second validation runs at the same time") })
			}
			handler.runValidation("file:///b", func() { runs.Add(100) })
		}
	})
	assert.EqualValues(t, 102, runs.Load())

	handler.runValidation("file:///a", func() { runs.Add(1) })
	assert.EqualValues(t, 103, runs.Load(), "a later change is validated")
}

type panickingProps struct{}

func (panickingProps) Get(string) *llx.Primitive            { panic("no props") }
func (panickingProps) Available() map[string]*llx.Primitive { panic("no props") }
func (panickingProps) All() map[string]*llx.Primitive       { panic("no props") }

func TestCompileMQL(t *testing.T) {
	handler := NewMQLHandler()

	bundle, err := compileMQL("1 == 1", nil, handler.combinedSchema, handler.cnqueryFeatures)
	require.NoError(t, err)
	assert.NotNil(t, bundle)

	_, err = compileMQL("props.a == 1", panickingProps{}, handler.combinedSchema, handler.cnqueryFeatures)
	assert.ErrorContains(t, err, "no props")

	// The longest query that is compiled does not need more stack than there is.
	_, err = compileMQL(strings.Repeat("[", maxMQLSize), nil, handler.combinedSchema, handler.cnqueryFeatures)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "too long")

	_, err = compileMQL(strings.Repeat("[", maxMQLSize+1), nil, handler.combinedSchema, handler.cnqueryFeatures)
	assert.ErrorContains(t, err, "too long")
}
