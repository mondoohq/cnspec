// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import "go.mondoo.com/cnspec/policy"

// scanOutcome counts what decides ScanResult.Ok, the same way for every
// reporter. A scan of a hostname has a domain asset next to its hosts, and a
// Kubernetes scan has kinds no policy covers: an asset that no policy
// applies to was not scanned, but it did not fail either. So such an asset
// fails the scan only when it leaves nothing scanned at all.
type scanOutcome struct {
	scanned       int
	failed        int
	notApplicable int
}

// addReport counts an asset that was scanned.
func (o *scanOutcome) addReport() { o.scanned++ }

// addError counts an asset that could not be scanned, by why.
func (o *scanOutcome) addError(err error) {
	if policy.IsNotApplicable(err) {
		o.notApplicable++
		return
	}
	o.failed++
}

// ok tells whether the scan as a whole worked: no asset failed, and the
// assets nothing applies to are not all there was.
func (o scanOutcome) ok() bool {
	return o.failed == 0 && (o.notApplicable == 0 || o.scanned > 0)
}
