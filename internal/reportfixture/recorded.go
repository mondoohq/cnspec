// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reportfixture

import (
	_ "embed"
	"encoding/json"

	"go.mondoo.com/cnspec/policy"
)

// ubuntuScan is a recorded `cnspec scan` of one Ubuntu host: real check results,
// real vulnerability report, 2.4 MB of it. The hand-built fixtures above are what
// the outcome-by-outcome assertions run on; this is what proves a converter
// survives a scan it did not have written for it.
//
//go:embed testdata/report-ubuntu.json
var ubuntuScan []byte

// UbuntuScan decodes the recorded scan. It is embedded rather than read from a
// path because it is shared by the reporters in cli/reporter and in reports/...,
// and a relative path would have to be written differently in each of them - and
// re-written again the next time one of them moves.
func UbuntuScan() (*policy.ReportCollection, error) {
	res := &policy.ReportCollection{}
	if err := json.Unmarshal(ubuntuScan, res); err != nil {
		return nil, err
	}
	return res, nil
}

// UbuntuScanJSON is the raw bytes of the recorded scan, for the callers that
// decode it into something other than a ReportCollection.
func UbuntuScanJSON() []byte {
	return ubuntuScan
}

// identicalChecksScan is a recorded `cnspec scan terraform plan` of
// testdata/identical-checks/tfplan.json with the policy in bundle.mql.yaml next
// to it, written with `-o json-full`. The policy has two checks with the same
// MQL, so they compile to one code id that runs once: Check A (impact 80) and
// Check B (impact 20, in preview). Both fail.
//
//go:embed testdata/identical-checks/report.json
var identicalChecksScan []byte

// The checks and the asset of IdenticalChecksScan.
const (
	IdenticalCheckA          = "//local.cnspec.io/run/local-execution/queries/check-a"
	IdenticalCheckB          = "//local.cnspec.io/run/local-execution/queries/check-b"
	IdenticalChecksAsset     = "//policy.api.mondoo.com/assets/3NEV1HXi0jjPKSAAPVzxevTp5PO"
	IdenticalChecksAssetName = "Terraform Plan tfplan"
)

// IdenticalChecksScan decodes the recorded scan of two checks that share a
// code id. A reporter that names a code id by one query reports only one of
// them.
func IdenticalChecksScan() (*policy.ReportCollection, error) {
	res := &policy.ReportCollection{}
	if err := json.Unmarshal(identicalChecksScan, res); err != nil {
		return nil, err
	}
	return res, nil
}

// exceptedChecksScan is a recorded `cnspec scan terraform plan` of
// testdata/excepted-checks/tfplan.json with the policy in bundle.mql.yaml next
// to it, written with `-o json-full`. All four checks fail, and each has MQL
// of its own. Check Scored (impact 80) is scored. Check Preview (impact 80) is
// set to preview by an override group, on the check itself. Check Preview
// Policy (impact 90) is in a policy that the root policy imports with
// `action: preview`, so the preview sits one level above the check. Check
// Ignored (impact 70) is in a group of type ignored, the way an upstream
// sends an exception: excepted, and not in preview.
//
//go:embed testdata/excepted-checks/report.json
var exceptedChecksScan []byte

// The checks of ExceptedChecksScan.
const (
	ExceptedCheckScored        = "//local.cnspec.io/run/local-execution/queries/check-scored"
	ExceptedCheckPreview       = "//local.cnspec.io/run/local-execution/queries/check-preview"
	ExceptedCheckPreviewPolicy = "//local.cnspec.io/run/local-execution/queries/check-preview-policy"
	ExceptedCheckIgnored       = "//local.cnspec.io/run/local-execution/queries/check-ignored"
)

// ExceptedChecksScan decodes the recorded scan of one scored check and three
// excepted ones, all failing.
func ExceptedChecksScan() (*policy.ReportCollection, error) {
	res := &policy.ReportCollection{}
	if err := json.Unmarshal(exceptedChecksScan, res); err != nil {
		return nil, err
	}
	return res, nil
}
