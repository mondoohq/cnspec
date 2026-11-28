// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package upload

import (
	"context"
	"fmt"
	"slices"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/upstream"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
	"google.golang.org/protobuf/encoding/protojson"
)

// reportFormatsResolver is the slice of the PolicyResolver client that lists
// the formats the platform converts. *policy.PolicyResolverClient satisfies it.
type reportFormatsResolver interface {
	GetSupportedReportFormats(ctx context.Context, in *policy.GetSupportedReportFormatsReq) (*policy.GetSupportedReportFormatsResp, error)
}

// SupportedReportFormats returns the report formats Mondoo Platform converts
// itself, sorted. A platform that predates the call answers with an error;
// callers treat any error as "the platform converts nothing". Returns
// ErrNoCredentials when no config is found (check with IsNoCredentials).
func SupportedReportFormats(ctx context.Context, opts Opts) ([]string, error) {
	creds, spaceMrn, err := LoadCredentials(opts)
	if err != nil {
		return nil, err
	}
	plugin, err := upstream.NewServiceAccountRangerPlugin(creds)
	if err != nil {
		return nil, fmt.Errorf("create auth plugin: %w", err)
	}
	resolver, err := policy.NewPolicyResolverClient(creds.ApiEndpoint, resolverHTTPClient(opts.HTTPClient), plugin)
	if err != nil {
		return nil, fmt.Errorf("create policy resolver client: %w", err)
	}
	return supportedReportFormats(ctx, resolver, spaceMrn)
}

func supportedReportFormats(ctx context.Context, r reportFormatsResolver, spaceMrn string) ([]string, error) {
	resp, err := r.GetSupportedReportFormats(ctx, &policy.GetSupportedReportFormatsReq{ScopeMrn: spaceMrn})
	if err != nil {
		return nil, fmt.Errorf("list the report formats Mondoo Platform converts: %w", err)
	}
	formats := slices.Clone(resp.GetFormats())
	slices.Sort(formats)
	return slices.Compact(formats), nil
}

// UploadReport uploads a third-party report file unconverted, for Mondoo
// Platform to convert with its converter for format. It uses the same upload
// as UploadFindings, with the report in place of findings, so opts.Delta and
// opts.CompleteKinds keep their meaning. Callers check the format against
// SupportedReportFormats first: a platform that predates report uploads
// rejects the file. Returns ErrNoCredentials when no config is found.
func UploadReport(ctx context.Context, opts Opts, format string, data []byte, source string) error {
	if format == "" {
		return fmt.Errorf("a report upload needs a format")
	}
	if len(data) == 0 {
		return fmt.Errorf("the report is empty")
	}

	creds, spaceMrn, err := LoadCredentials(opts)
	if err != nil {
		return err
	}
	plugin, err := upstream.NewServiceAccountRangerPlugin(creds)
	if err != nil {
		return fmt.Errorf("create auth plugin: %w", err)
	}
	resolver, err := policy.NewPolicyResolverClient(creds.ApiEndpoint, resolverHTTPClient(opts.HTTPClient), plugin)
	if err != nil {
		return fmt.Errorf("create policy resolver client: %w", err)
	}

	payload, err := protojson.Marshal(reportUploadRequest(opts, format, data, source, spaceMrn))
	if err != nil {
		return fmt.Errorf("marshal report upload: %w", err)
	}
	httpClient, err := putHTTPClient(opts.HTTPClient)
	if err != nil {
		return fmt.Errorf("create http client: %w", err)
	}
	if err := doUpload(ctx, resolver, httpClient, policy.UploadURLKind_UPLOAD_URL_KIND_THIRD_PARTY_FINDINGS, "application/json", payload, spaceMrn); err != nil {
		return err
	}

	log.Info().Int("bytes", len(data)).Str("format", format).Str("source", source).Msg("uploaded report to Mondoo Platform for conversion")
	return nil
}

// reportUploadRequest is findingsUploadRequest with the report in place of
// findings. The source defaults to the format.
func reportUploadRequest(opts Opts, format string, data []byte, source, spaceMrn string) *fex.FindingsUploadRequest {
	if source == "" {
		source = format
	}
	req := findingsUploadRequest(opts, nil, source, spaceMrn)
	// A report names its assets through the findings the platform converts it
	// to; components named up front would only duplicate them.
	req.ScannedComponents = nil
	req.Report = &fex.ThirdPartyReport{Format: format, Data: data}
	return req
}
