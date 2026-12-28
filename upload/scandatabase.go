// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package upload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/scanstats"
	"go.mondoo.com/mql/providers-sdk/v1/upstream"
	"google.golang.org/protobuf/types/known/anypb"
)

// ScanDatabaseResolver is the slice of the policy service the scan-database
// upload needs. *policy.Services and *policy.PolicyResolverClient satisfy it; a
// fake stands in for tests.
type ScanDatabaseResolver interface {
	GetUploadURL(ctx context.Context, in *policy.GetUploadURLReq) (*policy.GetUploadURLResp, error)
	ReportUploadCompleted(ctx context.Context, in *policy.ReportUploadCompletedReq) (*policy.Empty, error)
}

// ScanDatabaseOutcome is what a scan-database upload observed, so the caller
// can decide what to report. Keeping telemetry at the edge is what makes the
// retry logic testable without a global.
type ScanDatabaseOutcome struct {
	SessionID string
	// Attempts is the number of attempts actually made, not the budget. 1 on a
	// permanent error that failed fast; DefaultRetryAttempts when the budget was
	// spent.
	Attempts int
	// Last* describe the most recent FAILED attempt, and stay set even when a
	// later attempt succeeds — that is what a recovery report describes.
	LastKind   FailureKind
	LastStatus int
	LastResult Result
	LastBody   string
	LastErrMsg string
	// Result is the successful attempt, used for the upload stats.
	Result     Result
	BytesTotal int64
}

// Recovered reports whether the upload succeeded only after failing at least
// once. Callers use it to pick between the failure and recovery reports.
func (o ScanDatabaseOutcome) Recovered() bool { return o.Attempts > 1 }

// UploadScanDatabase uploads the scan database at path for the asset it was
// written for, with the service-account credentials opts selects. The upload is
// scoped to the asset, not to the space: assetMrn is the MRN the platform gave
// the asset. stats, when set, receives the upload metrics and is sent with the
// completion report. Returns ErrNoCredentials when no config is found (check
// with IsNoCredentials).
func UploadScanDatabase(ctx context.Context, opts Opts, assetMrn, path string, stats *scanstats.Collector) (ScanDatabaseOutcome, error) {
	creds, _, err := LoadCredentials(opts)
	if err != nil {
		return ScanDatabaseOutcome{}, err
	}
	plugin, err := upstream.NewServiceAccountRangerPlugin(creds)
	if err != nil {
		return ScanDatabaseOutcome{}, fmt.Errorf("create auth plugin: %w", err)
	}
	resolver, err := policy.NewPolicyResolverClient(creds.ApiEndpoint, resolverHTTPClient(opts.HTTPClient), plugin)
	if err != nil {
		return ScanDatabaseOutcome{}, fmt.Errorf("create policy resolver client: %w", err)
	}
	return UploadScanDatabaseWith(ctx, resolver, path, assetMrn, stats)
}

// UploadScanDatabaseWith runs the signed-URL upload handshake with bounded retries:
// request a URL, PUT the scan database, then report completion.
//
// GetUploadURL and the PUT share one retry block because signed URLs expire
// quickly (X-Goog-Expires=299) — reusing a URL across a backoff window would PUT
// against an expired URL and 403. A fresh URL per attempt avoids that, and the
// PUT is idempotent (same object key, same content) so repeating it is safe.
// This mirrors doUpload.
func UploadScanDatabaseWith(ctx context.Context, resolver ScanDatabaseResolver, scanDataPath, assetMrn string, stats *scanstats.Collector) (ScanDatabaseOutcome, error) {
	out := ScanDatabaseOutcome{}
	if info, err := os.Stat(scanDataPath); err == nil {
		out.BytesTotal = info.Size()
	}

	if err := upstream.WithRetry(ctx, "upload scan data", func() (bool, time.Duration, error) {
		out.Attempts++

		urlResp, err := resolver.GetUploadURL(ctx, &policy.GetUploadURLReq{
			Kind:     policy.UploadURLKind_UPLOAD_URL_KIND_SCAN_DATABASE_V0,
			ScopeMrn: assetMrn,
		})
		if err != nil {
			out.LastKind = FailureURLRequest
			out.LastErrMsg = "upload failed: could not get upload URL: " + RedactError(err)
			// Unauthenticated and PermissionDenied are permanent: fail fast
			// rather than spending the budget re-asking the same question.
			return upstream.RetryableRPCError(err), 0, err
		}
		out.SessionID = urlResp.UploadSessionId

		uploadURL := urlResp.UploadUrl
		if uploadURL == nil {
			out.LastKind = FailureURLRequest
			out.LastErrMsg = "upload failed: no upload URL for scan data store"
			// A server that returns no URL is broken, not busy.
			return false, 0, errors.New("no upload URL for scan data store")
		}

		res, err := UploadFile(ctx, uploadURL.Url, uploadURL.Headers, scanDataPath, "application/octet-stream")
		if err != nil {
			out.LastKind = ClassifyFailure(err)
			out.LastStatus = 0
			out.LastResult = res
			out.LastErrMsg = "upload failed: " + RedactError(err)
			// Transport failure — the connection_reset/wsasend/dial-timeout
			// class. Always worth another attempt.
			return true, 0, err
		}
		defer drainAndClose(res.Response.Body)

		if res.Response.StatusCode != http.StatusOK && res.Response.StatusCode != http.StatusCreated {
			// Truncate to 512 bytes to avoid leaking sensitive details. The
			// deferred drain consumes whatever is left.
			body, _ := io.ReadAll(io.LimitReader(res.Response.Body, 512))
			out.LastKind = FailureHTTPStatus
			out.LastStatus = res.Response.StatusCode
			out.LastResult = res
			out.LastBody = string(body)
			out.LastErrMsg = fmt.Sprintf("upload failed with status %d", res.Response.StatusCode)
			return upstream.RetryableHTTPStatus(res.Response.StatusCode),
				upstream.RetryAfter(res.Response.Header),
				fmt.Errorf("upload failed with status %d", res.Response.StatusCode)
		}

		out.Result = res
		return false, 0, nil
	}); err != nil {
		return out, err
	}

	// Success-path baseline: without these, a slow failing upload cannot be
	// compared against the normal distribution. Records the successful attempt,
	// not the sum across retries.
	if stats != nil {
		stats.AddDuration(scanstats.MetricUploadDuration, out.Result.Duration)
		if secs := out.Result.Duration.Seconds(); secs > 0 {
			stats.AddDouble(scanstats.MetricUploadThroughput, "bps", float64(out.Result.BytesSent*8)/secs)
		}
	}

	req := &policy.ReportUploadCompletedReq{
		UploadSessionId: out.SessionID,
		ScopeMrn:        assetMrn,
	}
	if stats != nil {
		if s := stats.ToProto(); s != nil {
			if details, aerr := anypb.New(s); aerr != nil {
				log.Warn().Err(aerr).Msg("failed to encode scan statistics; sending upload confirmation without them")
			} else {
				req.Details = details
			}
		}
	}

	// The PUT already succeeded, so the object IS in the bucket. Losing the
	// completion call means the platform never learns the data arrived and
	// discards it anyway, so this is worth retrying.
	if err := upstream.RetryRPC(ctx, "report upload completed", func() error {
		_, err := resolver.ReportUploadCompleted(ctx, req)
		return err
	}); err != nil {
		out.LastKind = FailureReportRPC
		out.LastErrMsg = "upload failed: could not report completion: " + RedactError(err)
		return out, err
	}

	return out, nil
}

// drainAndClose reads a response body to EOF before closing it. Go's transport
// only recycles a connection whose body was fully consumed, and with no
// api_proxy configured UploadFile runs on http.DefaultTransport's process-wide
// pool — so a body left undrained costs a pooled connection on every scan.
// Errors are ignored deliberately: this runs on the way out and must not mask
// the upload's own result.
func drainAndClose(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, body)
	_ = body.Close()
}
