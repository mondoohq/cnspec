// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package upload

import (
	"context"
	"errors"
	"slices"
	"testing"

	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/sbomupload"
	"go.mondoo.com/mql/sbom"
	"go.mondoo.com/ranger-rpc/codes"
	"go.mondoo.com/ranger-rpc/status"
)

type fakeUploader struct {
	got  *sbomupload.BulkUploadSbomRequest
	resp *sbomupload.BulkUploadSbomResponse
	err  error
}

func (f *fakeUploader) BulkUploadSbom(_ context.Context, in *sbomupload.BulkUploadSbomRequest) (*sbomupload.BulkUploadSbomResponse, error) {
	f.got = in
	return f.resp, f.err
}

// fakeCompletion records ReportUploadCompleted requests; failFor maps a scope
// MRN to the error returned for it.
type fakeCompletion struct {
	reqs    []*policy.ReportUploadCompletedReq
	failFor map[string]error
}

func (f *fakeCompletion) ReportUploadCompleted(_ context.Context, in *policy.ReportUploadCompletedReq) (*policy.Empty, error) {
	f.reqs = append(f.reqs, in)
	if err := f.failFor[in.GetScopeMrn()]; err != nil {
		return nil, err
	}
	return &policy.Empty{}, nil
}

func TestUploadSBOM(t *testing.T) {
	boms := []*sbom.Sbom{{Packages: []*sbom.Package{{Name: "openssl", Version: "1.1.1"}}}}
	fu := &fakeUploader{resp: &sbomupload.BulkUploadSbomResponse{Count: 1, AssetMrns: []string{"//a/1"}}}
	fc := &fakeCompletion{}

	res, err := uploadSBOM(context.Background(), fu, fc, "//captain.api.mondoo.app/spaces/s1", boms, true)
	if err != nil {
		t.Fatalf("uploadSBOM: %v", err)
	}
	if res.Stored != 1 || res.Scored != 1 || len(res.Failed) != 0 {
		t.Errorf("result = %+v, want stored 1, scored 1, no failures", res)
	}
	if fu.got.GetSpaceMrn() != "//captain.api.mondoo.app/spaces/s1" {
		t.Errorf("space = %q", fu.got.GetSpaceMrn())
	}
	if !fu.got.GetCreateAssets() {
		t.Error("create_assets not forwarded")
	}
	if len(fu.got.GetSboms()) != 1 {
		t.Errorf("sboms not forwarded: %+v", fu.got.GetSboms())
	}
}

// createAssets must reach the wire as sent: forwarding it as a constant true
// would silently create assets for a caller that asked not to.
func TestUploadSBOMCreateAssetsFalse(t *testing.T) {
	fu := &fakeUploader{resp: &sbomupload.BulkUploadSbomResponse{}}
	if _, err := uploadSBOM(context.Background(), fu, &fakeCompletion{}, "s1", []*sbom.Sbom{{}}, false); err != nil {
		t.Fatalf("uploadSBOM: %v", err)
	}
	if fu.got.GetCreateAssets() {
		t.Error("create_assets = true, want false")
	}
}

// A nil response with a nil error must read as zero rather than panic, and
// report no completion.
func TestUploadSBOMNilResponse(t *testing.T) {
	fc := &fakeCompletion{}
	res, err := uploadSBOM(context.Background(), &fakeUploader{}, fc, "s1", []*sbom.Sbom{{}}, true)
	if err != nil {
		t.Fatalf("uploadSBOM: %v", err)
	}
	if res.Stored != 0 || res.Scored != 0 || len(res.Failed) != 0 {
		t.Errorf("result = %+v, want zero", res)
	}
	if len(fc.reqs) != 0 {
		t.Errorf("completion calls = %d, want 0", len(fc.reqs))
	}
}

func TestUploadSBOMNoAssetMrns(t *testing.T) {
	fu := &fakeUploader{resp: &sbomupload.BulkUploadSbomResponse{Count: 1}}
	fc := &fakeCompletion{}
	res, err := uploadSBOM(context.Background(), fu, fc, "s1", []*sbom.Sbom{{}}, true)
	if err != nil {
		t.Fatalf("uploadSBOM: %v", err)
	}
	if res.Stored != 1 || res.Scored != 0 {
		t.Errorf("result = %+v, want stored 1, scored 0", res)
	}
	if len(fc.reqs) != 0 {
		t.Errorf("completion calls = %d, want 0", len(fc.reqs))
	}
}

// Completion is reported once per returned asset MRN, with the third-party
// session id and the asset as scope.
func TestUploadSBOMReportsCompletionPerAsset(t *testing.T) {
	mrns := []string{"//a/1", "//a/2", "//a/3"}
	fu := &fakeUploader{resp: &sbomupload.BulkUploadSbomResponse{Count: 3, AssetMrns: mrns}}
	fc := &fakeCompletion{}

	res, err := uploadSBOM(context.Background(), fu, fc, "s1", []*sbom.Sbom{{}}, true)
	if err != nil {
		t.Fatalf("uploadSBOM: %v", err)
	}
	if res.Scored != 3 {
		t.Errorf("scored = %d, want 3", res.Scored)
	}
	if len(fc.reqs) != len(mrns) {
		t.Fatalf("completion calls = %d, want %d", len(fc.reqs), len(mrns))
	}
	for i, req := range fc.reqs {
		if req.GetUploadSessionId() != "UPLOAD_URL_KIND_THIRD_PARTY_FINDINGS-cnspec-true" {
			t.Errorf("call %d: session id = %q", i, req.GetUploadSessionId())
		}
		if req.GetScopeMrn() != mrns[i] {
			t.Errorf("call %d: scope = %q, want %q", i, req.GetScopeMrn(), mrns[i])
		}
	}
}

// A failed completion report must not fail the command (the SBOM is stored):
// the other assets are still reported and the failure shows in the result. A
// PermissionDenied status is permanent, so RetryRPC does not back off.
func TestUploadSBOMCompletionFailureIsNotFatal(t *testing.T) {
	mrns := []string{"//a/1", "//a/2", "//a/3"}
	fu := &fakeUploader{resp: &sbomupload.BulkUploadSbomResponse{Count: 3, AssetMrns: mrns}}
	fc := &fakeCompletion{failFor: map[string]error{
		"//a/2": status.Error(codes.PermissionDenied, "denied"),
	}}

	res, err := uploadSBOM(context.Background(), fu, fc, "s1", []*sbom.Sbom{{}}, true)
	if err != nil {
		t.Fatalf("uploadSBOM: %v", err)
	}
	if len(fc.reqs) != 3 {
		t.Errorf("completion calls = %d, want 3", len(fc.reqs))
	}
	if res.Stored != 3 || res.Scored != 2 {
		t.Errorf("result = %+v, want stored 3, scored 2", res)
	}
	if !slices.Equal(res.Failed, []string{"//a/2"}) {
		t.Errorf("failed = %v, want [//a/2]", res.Failed)
	}
}

func TestUploadSBOMError(t *testing.T) {
	fu := &fakeUploader{err: errors.New("boom")}
	fc := &fakeCompletion{}
	if _, err := uploadSBOM(context.Background(), fu, fc, "s1", []*sbom.Sbom{{}}, false); err == nil {
		t.Fatal("expected error")
	}
	if len(fc.reqs) != 0 {
		t.Errorf("completion calls = %d, want 0", len(fc.reqs))
	}
}
