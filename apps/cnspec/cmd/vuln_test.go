// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/upload"
	cr "go.mondoo.com/mql/cli/reporter"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestVulnAnalysisError(t *testing.T) {
	t.Run("no credentials is an error that says how to log in", func(t *testing.T) {
		// upload.ScanSBOM wraps ErrNoCredentials when no service account is found.
		err := vulnAnalysisError(fmt.Errorf("load credentials: %w", upload.ErrNoCredentials))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no vulnerabilities were analysed")
		assert.Contains(t, err.Error(), "cnspec login")
	})

	t.Run("any other failure keeps its cause", func(t *testing.T) {
		cause := errors.New("connection refused")
		err := vulnAnalysisError(cause)
		require.Error(t, err)
		assert.ErrorIs(t, err, cause)
		assert.NotContains(t, err.Error(), "cnspec login")
	})
}

func TestVulnBom(t *testing.T) {
	scanned := func(t *testing.T) *cr.DataValues {
		v, err := structpb.NewValue(map[string]any{"asset": map[string]any{"name": "host"}})
		require.NoError(t, err)
		return &cr.DataValues{Values: map[string]*cr.DataValue{"query": {Content: v}}}
	}

	t.Run("a scanned asset without packages", func(t *testing.T) {
		bom, err := vulnBom(&cr.Report{
			Assets: map[string]*cr.Asset{"//assets/1": {Name: "host"}},
			Data:   map[string]*cr.DataValues{"//assets/1": scanned(t)},
		})
		require.NoError(t, err)
		assert.Equal(t, "host", bom.Asset.Name)
	})

	t.Run("a scan error", func(t *testing.T) {
		_, err := vulnBom(&cr.Report{
			Assets: map[string]*cr.Asset{"//assets/1": {Name: "host"}},
			Data:   map[string]*cr.DataValues{"//assets/1": scanned(t)},
			Errors: map[string]string{"//assets/1": "connection reset"},
		})
		require.ErrorIs(t, err, errBomGenerationFailed)
		assert.ErrorContains(t, err, "no vulnerabilities were analysed")
		assert.ErrorContains(t, err, `asset "host": connection reset`)
	})

	t.Run("an asset without data", func(t *testing.T) {
		_, err := vulnBom(&cr.Report{Assets: map[string]*cr.Asset{"//assets/1": {Name: "host"}}})
		require.ErrorIs(t, err, errBomGenerationFailed)
		assert.ErrorContains(t, err, `asset "host": no data points found`)
	})

	t.Run("no asset", func(t *testing.T) {
		_, err := vulnBom(&cr.Report{})
		assert.ErrorContains(t, err, "no asset was scanned")
	})

	t.Run("several assets", func(t *testing.T) {
		_, err := vulnBom(&cr.Report{
			Assets: map[string]*cr.Asset{"//assets/1": {Name: "a"}, "//assets/2": {Name: "b"}},
			Data:   map[string]*cr.DataValues{"//assets/1": scanned(t), "//assets/2": scanned(t)},
		})
		assert.ErrorContains(t, err, "more than one asset")
	})
}
