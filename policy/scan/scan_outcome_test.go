// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
)

// notApplicableErr is what the resolver returns for an asset no policy
// applies to, wrapped the way the retry around the resolver wraps it.
func notApplicableErr() error {
	err := policy.NewAssetMatchError("//policy.api.mondoo.app/assets/x", "policies", "no-matching-policy", nil, nil)
	return fmt.Errorf("ResolveAndUpdateJobs (after 1 attempt(s)): %w", err)
}

func TestScanOutcome(t *testing.T) {
	var o scanOutcome
	assert.True(t, o.ok(), "nothing happened")

	o.addError(notApplicableErr())
	assert.False(t, o.ok(), "nothing was scanned: the scan fails")

	o.addReport()
	assert.True(t, o.ok(), "one asset was scanned: the asset nothing applies to does not fail the scan")

	o.addError(errors.New("connection refused"))
	assert.False(t, o.ok(), "an asset that failed still fails the scan")
}

// TestReportersNotApplicable checks the three reporters agree: an asset no
// policy applies to fails the scan only when no asset was scanned.
func TestReportersNotApplicable(t *testing.T) {
	scanned := &inventory.Asset{Mrn: "//assets/host", Name: "203.0.113.7"}
	domain := &inventory.Asset{Mrn: "//assets/domain", Name: "example.com"}
	report := &AssetReport{Report: &policy.Report{}}

	for name, mk := range map[string]func() Reporter{
		"aggregate": func() Reporter { return NewAggregateReporter() },
		"error":     NewErrorReporter,
		"none":      NewNoOpReporter,
	} {
		t.Run(name, func(t *testing.T) {
			r := mk()
			r.AddScanError(domain, notApplicableErr())
			assert.False(t, r.Reports().Ok, "only an asset nothing applies to")

			r.AddReport(scanned, report)
			assert.True(t, r.Reports().Ok, "a scanned asset next to it")

			r.AddScanError(&inventory.Asset{Mrn: "//assets/down", Name: "down"}, errors.New("connection refused"))
			assert.False(t, r.Reports().Ok, "a real failure")
		})
	}
}

func TestAggregateReporterKeepsNotApplicableReason(t *testing.T) {
	r := NewAggregateReporter()
	r.AddReport(&inventory.Asset{Mrn: "//assets/host"}, &AssetReport{Report: &policy.Report{}})
	r.AddScanError(&inventory.Asset{Mrn: "//assets/domain"}, notApplicableErr())
	full := r.Reports().GetFull()
	assert.Contains(t, full.Errors["//assets/domain"], "asset doesn't support any policies", "the report still says why the asset has no result")
}
