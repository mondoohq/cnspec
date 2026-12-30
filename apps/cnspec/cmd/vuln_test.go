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
