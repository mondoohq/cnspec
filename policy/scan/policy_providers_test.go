// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy"
)

func TestAppliedPolicies(t *testing.T) {
	resolved := &policy.ResolvedPolicy{CollectorJob: &policy.CollectorJob{ReportingJobs: map[string]*policy.ReportingJob{
		"uuid-1": {QrId: "root"},
		"uuid-2": {QrId: "//policy.api.mondoo.app/policies/linux-security"},
		"uuid-3": {QrId: "//policy.api.mondoo.app/queries/sshd-config"},
	}}}

	assert.Equal(t, map[string]struct{}{
		"root": {},
		"//policy.api.mondoo.app/policies/linux-security": {},
		"//policy.api.mondoo.app/queries/sshd-config":     {},
	}, appliedPolicies(resolved))

	assert.Empty(t, appliedPolicies(nil))
}

// A scan without the bundle of the space, or without an upstream, installs
// nothing after the resolve.
func TestInstallProvidersOfAppliedPolicies_NothingToInstall(t *testing.T) {
	withoutBundle := &localAssetScanner{job: &AssetJob{}, services: &policy.LocalServices{Upstream: &policy.Services{}}, autoUpdate: true}
	assert.NoError(t, withoutBundle.installProvidersOfAppliedPolicies(&policy.ResolvedPolicy{}))

	bundle := &policy.Bundle{Policies: []*policy.Policy{{Mrn: "p", Require: []*policy.Requirement{{Provider: "not-a-provider"}}}}}
	withoutUpstream := &localAssetScanner{job: &AssetJob{Bundle: bundle}, services: &policy.LocalServices{}, autoUpdate: true}
	assert.NoError(t, withoutUpstream.installProvidersOfAppliedPolicies(&policy.ResolvedPolicy{}))
}
