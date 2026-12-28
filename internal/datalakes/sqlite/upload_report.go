// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package sqlite

import (
	"strconv"

	"go.mondoo.com/cnspec/upload"
)

// uploadReportKind selects which client report an outcome becomes. The values
// are read by the platform's error-report handler to pick the record type, so
// they are part of the wire contract — do not change them casually.
type uploadReportKind string

const (
	uploadReportKindFailure   uploadReportKind = "upload_failure"
	uploadReportKindRecovered uploadReportKind = "upload_recovered"
)

// uploadOutcomeTags builds the health.SendError tags for an upload outcome.
// Both report kinds carry the same fields — a recovery describes the last
// failure before success, so "what was it fighting" survives either way.
func uploadOutcomeTags(kind uploadReportKind, out upload.ScanDatabaseOutcome, assetMrn string) map[string]string {
	tags := uploadFailureTags(out.SessionID, assetMrn, out.LastKind, out.LastStatus, out.LastResult, out.BytesTotal)
	tags["reportKind"] = string(kind)
	tags["attempts"] = strconv.Itoa(out.Attempts)
	if out.LastBody != "" {
		tags["responseBody"] = out.LastBody
	}
	return tags
}
