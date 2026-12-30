// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package upload

import (
	"context"
	"fmt"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/upstream"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/sbomupload"
	"go.mondoo.com/mql/sbom"
)

// sbomUploader is the slice of the Sbom client that UploadSBOM needs; a fake can
// stand in for tests.
type sbomUploader interface {
	BulkUploadSbom(ctx context.Context, in *sbomupload.BulkUploadSbomRequest) (*sbomupload.BulkUploadSbomResponse, error)
}

// completionReporter is the slice of the PolicyResolver client that signals a
// finished upload. *policy.PolicyResolverClient satisfies it.
type completionReporter interface {
	ReportUploadCompleted(ctx context.Context, in *policy.ReportUploadCompletedReq) (*policy.Empty, error)
}

// sbomUploadSessionID is the upload session id sent with ReportUploadCompleted
// after an SBOM upload. The platform recognizes
// UPLOAD_URL_KIND_THIRD_PARTY_FINDINGS[-<source>-<mondooEnrichment>] as a
// third-party upload: it skips the upload-record lookup and emits the
// scan-finished event that starts scoring. Sbom.BulkUploadSbom only stores the
// SBOM, so without this signal the asset is never scored. The source ("cnspec")
// must not contain '-'.
var sbomUploadSessionID = policy.UploadURLKind_UPLOAD_URL_KIND_THIRD_PARTY_FINDINGS.String() + "-cnspec-true"

// SBOMUploadResult reports what UploadSBOM did.
type SBOMUploadResult struct {
	// Stored is the number of SBOMs the platform stored.
	Stored int
	// Scored is the number of assets for which upload completion was reported,
	// which is what starts scoring on the platform.
	Scored int
	// Failed lists the MRNs of assets whose completion report failed. Their SBOM
	// is stored but not scored.
	Failed []string
}

// UploadSBOM uploads SBOMs to Mondoo Platform via Sbom.BulkUploadSbom, then
// reports upload completion for each resulting asset via
// PolicyResolver.ReportUploadCompleted. BulkUploadSbom only stores the SBOMs;
// the platform starts scoring (vulnerability enrichment) once completion is
// reported. The client computes no VEX. createAssets lets the platform create
// assets it does not yet know, from the SBOM's own asset identification.
//
// A failed completion report for an asset does not fail the call, because the
// SBOM is already stored; the asset is listed in SBOMUploadResult.Failed.
//
// This is the "store and score" path, distinct from ScanSBOM ("scan for
// results"), which returns VEX for the caller to display or upload.
func UploadSBOM(ctx context.Context, opts Opts, boms []*sbom.Sbom, createAssets bool) (SBOMUploadResult, error) {
	creds, spaceMrn, err := LoadCredentials(opts)
	if err != nil {
		return SBOMUploadResult{}, err
	}
	plugin, err := upstream.NewServiceAccountRangerPlugin(creds)
	if err != nil {
		return SBOMUploadResult{}, fmt.Errorf("create auth plugin: %w", err)
	}
	client, err := sbomupload.NewSbomClient(creds.ApiEndpoint, resolverHTTPClient(opts.HTTPClient), plugin)
	if err != nil {
		return SBOMUploadResult{}, fmt.Errorf("create sbom upload client: %w", err)
	}
	resolver, err := policy.NewPolicyResolverClient(creds.ApiEndpoint, resolverHTTPClient(opts.HTTPClient), plugin)
	if err != nil {
		return SBOMUploadResult{}, fmt.Errorf("create policy resolver client: %w", err)
	}
	return uploadSBOM(ctx, client, resolver, spaceMrn, boms, createAssets)
}

// uploadSBOM is the testable core: it issues the upload and the completion
// reports against injected clients.
func uploadSBOM(ctx context.Context, client sbomUploader, resolver completionReporter, spaceMrn string, boms []*sbom.Sbom, createAssets bool) (SBOMUploadResult, error) {
	resp, err := client.BulkUploadSbom(ctx, &sbomupload.BulkUploadSbomRequest{
		SpaceMrn:     spaceMrn,
		Sboms:        boms,
		CreateAssets: createAssets,
	})
	if err != nil {
		return SBOMUploadResult{}, fmt.Errorf("upload sbom: %w", err)
	}
	// The getters are nil-safe (generated proto), so a nil resp on a nil err
	// yields an empty result rather than panicking.
	res := SBOMUploadResult{Stored: int(resp.GetCount())}
	for _, assetMrn := range resp.GetAssetMrns() {
		err := upstream.RetryRPC(ctx, "signal upload completed", func() error {
			_, err := resolver.ReportUploadCompleted(ctx, &policy.ReportUploadCompletedReq{
				UploadSessionId: sbomUploadSessionID,
				ScopeMrn:        assetMrn,
			})
			return err
		})
		if err != nil {
			log.Warn().Err(err).Str("asset", assetMrn).Msg("SBOM stored, but reporting upload completion failed; the asset is not scored")
			res.Failed = append(res.Failed, assetMrn)
			continue
		}
		res.Scored++
	}
	return res, nil
}
