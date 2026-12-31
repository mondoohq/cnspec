// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package inmemory

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
)

// findingsRecordingWriter is a DataStore that keeps findings for one asset.
type findingsRecordingWriter struct {
	recordingWriter
	assetMrn string
	findings []*fex.FindingDocument
	sources  []policy.FindingSource
}

func (w *findingsRecordingWriter) KeepsFindings(assetMrn string) bool {
	return assetMrn == w.assetMrn
}

func (w *findingsRecordingWriter) WriteFindings(_ context.Context, _ string, findings []*fex.FindingDocument) error {
	w.findings = append(w.findings, findings...)
	return nil
}

func (w *findingsRecordingWriter) WriteFindingSources(_ context.Context, _ string, sources []policy.FindingSource) error {
	w.sources = append(w.sources, sources...)
	return nil
}

func TestDb_Findings(t *testing.T) {
	ctx := context.Background()
	docs := []*fex.FindingDocument{{Finding: &fex.FindingDocument_Fex{Fex: &fex.FindingExchange{Id: "a"}}}}
	sources := []policy.FindingSource{{Source: "yara", Complete: true}}

	t.Run("the default cache keeps no findings", func(t *testing.T) {
		db, _, err := NewServices(nil)
		require.NoError(t, err)
		assert.False(t, db.KeepsFindings("//assets/a1"))
		assert.NoError(t, db.WriteFindings(ctx, "//assets/a1", docs))
		assert.NoError(t, db.WriteFindingSources(ctx, "//assets/a1", sources))
	})

	t.Run("a writer that keeps findings receives them", func(t *testing.T) {
		w := &findingsRecordingWriter{assetMrn: "//assets/a1"}
		db, _, err := NewServices(nil, WithDataWriter(w))
		require.NoError(t, err)
		assert.True(t, db.KeepsFindings("//assets/a1"))
		assert.False(t, db.KeepsFindings("//assets/other"))
		require.NoError(t, db.WriteFindings(ctx, "//assets/a1", docs))
		require.NoError(t, db.WriteFindingSources(ctx, "//assets/a1", sources))
		assert.Equal(t, docs, w.findings)
		assert.Equal(t, sources, w.sources)
	})
}
