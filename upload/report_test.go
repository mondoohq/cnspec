// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package upload

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
)

const testSpace = "//captain.api.mondoo.app/spaces/test"

func TestReportUploadRequest(t *testing.T) {
	data := []byte(`{"some":"report"}`)

	t.Run("full upload carries the report, no findings, and an import time", func(t *testing.T) {
		req := reportUploadRequest(Opts{CompleteKinds: []fex.FindingKind{fex.FindingKind_FINDING_KIND_FINDING}}, "nessus", data, "", testSpace)
		require.NotNil(t, req.GetReport())
		assert.Equal(t, "nessus", req.GetReport().GetFormat())
		assert.Equal(t, data, req.GetReport().GetData())
		assert.Empty(t, req.GetFindings())
		assert.Equal(t, "nessus", req.GetSource(), "the source defaults to the format")
		assert.Equal(t, testSpace, req.GetSpaceMrn())
		assert.NotNil(t, req.GetImportStartedAt())
		assert.Equal(t, []fex.FindingKind{fex.FindingKind_FINDING_KIND_FINDING}, req.GetCompleteKinds())
		assert.True(t, req.GetCreateAssets())
	})

	t.Run("delta closes nothing by absence", func(t *testing.T) {
		req := reportUploadRequest(Opts{Delta: true}, "nessus", data, "scanner-a", testSpace)
		assert.Nil(t, req.GetImportStartedAt())
		assert.Equal(t, "scanner-a", req.GetSource())
	})

	t.Run("scanned components are not sent with a report", func(t *testing.T) {
		opts := Opts{ScannedComponents: []*fex.Component{{Id: "repo"}}}
		req := reportUploadRequest(opts, "nessus", data, "", testSpace)
		assert.Empty(t, req.GetScannedComponents())
	})
}

type fakeFormatsResolver struct {
	formats []string
	err     error
	gotReq  *policy.GetSupportedReportFormatsReq
}

func (f *fakeFormatsResolver) GetSupportedReportFormats(_ context.Context, in *policy.GetSupportedReportFormatsReq) (*policy.GetSupportedReportFormatsResp, error) {
	f.gotReq = in
	if f.err != nil {
		return nil, f.err
	}
	return &policy.GetSupportedReportFormatsResp{Formats: f.formats}, nil
}

func TestSupportedReportFormats(t *testing.T) {
	r := &fakeFormatsResolver{formats: []string{"zeta", "alpha", "zeta"}}
	got, err := supportedReportFormats(context.Background(), r, testSpace)
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha", "zeta"}, got)
	assert.Equal(t, testSpace, r.gotReq.GetScopeMrn())

	_, err = supportedReportFormats(context.Background(), &fakeFormatsResolver{err: errors.New("not found")}, testSpace)
	assert.Error(t, err)
}

func TestUploadReportRejectsEmptyInput(t *testing.T) {
	assert.Error(t, UploadReport(context.Background(), Opts{}, "", []byte("x"), ""))
	assert.Error(t, UploadReport(context.Background(), Opts{}, "nessus", nil, ""))
}
