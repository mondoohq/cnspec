// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"strconv"
	"strings"
	"sync"

	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/cli/theme"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	pbStatus "go.mondoo.com/ranger-rpc/status"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
)

type ErrorReporter struct {
	mu              sync.Mutex
	assets          map[string]*inventory.Asset // by the key in errors
	errors          map[string]string
	outcome         scanOutcome
	worstScore      *policy.Score
	worstCheckScore *policy.Score
}

func NewErrorReporter() Reporter {
	return &ErrorReporter{assets: make(map[string]*inventory.Asset), errors: make(map[string]string)}
}

func (r *ErrorReporter) AddReport(asset *inventory.Asset, results *AssetReport) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.outcome.addReport()
	r.worstScore = lowerScore(r.worstScore, results.Report.GetScore())
	r.worstCheckScore = lowerScore(r.worstCheckScore, policy.WorstCheckScore(results.ResolvedPolicy, results.Report))
}

func (r *ErrorReporter) AddBundle(bundle *policy.Bundle) {}

func (c *ErrorReporter) AddScanError(asset *inventory.Asset, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.errors == nil {
		c.errors = make(map[string]string)
	}
	c.outcome.addError(err)
	name := uniqueAssetKey(findNameForAsset(asset), asset, c.assets)
	errMsg := assetScanErrToString(asset, err)
	c.assets[name] = asset
	c.errors[name] = errMsg
}

func (r *ErrorReporter) Reports() *ScanResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	return &ScanResult{
		Ok:              r.outcome.ok(),
		WorstScore:      r.worstScore,
		WorstCheckScore: r.worstCheckScore,
		Result:          &ScanResult_Errors{Errors: &ErrorCollection{Errors: r.errors}},
	}
}

// uniqueAssetKey is base if no other asset in taken has it, or base with a
// number.
func uniqueAssetKey(base string, asset *inventory.Asset, taken map[string]*inventory.Asset) string {
	key := base
	for n := 2; ; n++ {
		other, ok := taken[key]
		if !ok || other == asset || asset.GetMrn() != "" && other.GetMrn() == asset.GetMrn() {
			return key
		}
		key = base + " (" + strconv.Itoa(n) + ")"
	}
}

func findNameForAsset(assetObj *inventory.Asset) string {
	if assetObj == nil {
		return "unknown"
	}
	if assetObj.Name != "" {
		return assetObj.Name
	}
	if assetObj.Mrn != "" {
		return assetObj.Mrn
	}
	return "unknown"
}

func assetScanErrToString(assetObj *inventory.Asset, err error) string {
	st, ok := pbStatus.FromError(err)
	if !ok {
		return err.Error()
	}

	builder := strings.Builder{}
	builder.WriteString(st.Message())
	builder.WriteRune('\n')

	// print error details (optional)
	for _, detail := range st.Details() {
		switch t := detail.(type) {
		case *errdetails.ErrorInfo:
			if t.Domain == policy.POLICY_SERVICE_NAME {
				switch t.Reason {
				case "no-matching-policy":
					builder.WriteString("We could not find a policy that matches your asset.\n")
					if t.Metadata != nil {
						builder.WriteString("Enable policies at: ")
						builder.WriteString(theme.DefaultTheme.Secondary(assetObj.Url))
						builder.WriteRune('\n')
					}
				}
			}
		}
	}

	return builder.String()
}
