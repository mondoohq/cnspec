// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
	"google.golang.org/protobuf/proto"
)

func TestCollectionRoundTrip(t *testing.T) {
	want, err := reportfixture.UbuntuScan()
	require.NoError(t, err)

	var buf bytes.Buffer
	require.NoError(t, WriteCollection(want, &buf))
	path := filepath.Join(t.TempDir(), "report.json")
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))

	got, err := LoadCollectionFile(path)
	require.NoError(t, err)
	assert.True(t, proto.Equal(want, got))

	require.NoError(t, os.WriteFile(path, []byte(`{"assets":{},"scores":{}}`), 0o600))
	_, err = LoadCollectionFile(path)
	assert.ErrorContains(t, err, "json-full")
}
