// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"sync"

	"go.mondoo.com/cnspec/policy"
)

// vulnResultHints keeps, per asset MRN, what SynchronizeAssets said about the
// asset's vulnerability result before its scan. An asset whose platform can
// never have a vulnerability report is answered from here, without a
// GetUploadVulnResult call after its upload. It lives as long as one scan job;
// a nil *vulnResultHints records nothing and knows nothing.
type vulnResultHints struct {
	states sync.Map // asset MRN -> policy.VulnResultState
}

// record keeps the state the platform sent for an asset. UNSPECIFIED, which is
// also what a server that predates the field sends, is not kept: the scan asks
// after the upload as before.
func (h *vulnResultHints) record(assetMrn string, state policy.VulnResultState) {
	if h == nil || assetMrn == "" || state == policy.VulnResultState_VULN_RESULT_STATE_UNSPECIFIED {
		return
	}
	h.states.Store(assetMrn, state)
}

// take returns the state recorded for an asset and forgets it, or UNSPECIFIED
// when there is none.
func (h *vulnResultHints) take(assetMrn string) policy.VulnResultState {
	if h == nil || assetMrn == "" {
		return policy.VulnResultState_VULN_RESULT_STATE_UNSPECIFIED
	}
	v, ok := h.states.LoadAndDelete(assetMrn)
	if !ok {
		return policy.VulnResultState_VULN_RESULT_STATE_UNSPECIFIED
	}
	return v.(policy.VulnResultState)
}
