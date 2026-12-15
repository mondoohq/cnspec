// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/datalakes/inmemory"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

// An overlay is a policy that imports another policy and adjusts one of its
// checks. The interesting case is the one the platform actually serves: the
// imported policy is owned by a different scope (Mondoo's) and is not part of
// the uploaded bundle at all. See mondoohq/server#20175.
const overlayBasePolicy = `
owner_mrn: //policy.api.mondoo.app
policies:
- uid: mondoo-aws-security
  name: Mondoo AWS Security
  version: 1.0.0
  groups:
  - title: kms
    filters: "true"
    checks:
    - uid: kms-key-no-public-access
      title: KMS keys must not be publicly accessible
      mql: "false"
`

func overlayServices(t *testing.T) *policy.LocalServices {
	runtime := testutils.LinuxMock()
	_, srv, err := inmemory.NewServices(runtime)
	require.NoError(t, err)
	return srv
}

// baseCheckMrn is the MRN the imported policy owns. An override has to end up
// pointing at exactly this, or it adjusts nothing.
const baseCheckMrn = "//policy.api.mondoo.app/queries/kms-key-no-public-access"

// replacementCheckMrn is the MRN of the check that the policy overlay-test
// defines when it replaces the query of the check with baseCheckMrn.
const replacementCheckMrn = "//captain.api.mondoo.app/spaces/acme/queries/overlay-test-kms-key-no-public-access"

func TestOverlay_CrossScopeMqlOverride(t *testing.T) {
	ctx := context.Background()
	srv := overlayServices(t)

	_, err := srv.SetBundle(ctx, parseBundle(t, overlayBasePolicy))
	require.NoError(t, err)

	// The override names the check by uid, which is the only form the platform
	// accepts - a global query mrn written by hand is rejected by the server's
	// authz layer, and rightly so.
	_, err = srv.SetBundle(ctx, parseBundle(t, `
owner_mrn: //captain.api.mondoo.app/spaces/acme
policies:
- uid: overlay-test
  name: Overlay test
  version: 1.0.0
  groups:
  - type: import
    policies:
    - mrn: //policy.api.mondoo.app/policies/mondoo-aws-security
  - type: override
    title: corrected checks
    filters: "true"
    checks:
    - uid: kms-key-no-public-access
      impact: 10
      action: modify
      mql: "true"
`))
	require.NoError(t, err)

	// The override must NOT have been written to the row the imported policy
	// owns. That row is shared by every policy - and every tenant - using it.
	base, err := srv.DataLake.GetQuery(ctx, baseCheckMrn)
	require.NoError(t, err)
	assert.Equal(t, "false", base.Mql, "the imported policy's own check was rewritten")
	assert.Equal(t, "KMS keys must not be publicly accessible", base.Title)
	assert.Nil(t, base.Impact.GetValue(), "the imported policy's own impact was rewritten")

	// The entry replaces the query, so it is a check that the overlay defines.
	// Its uid has the uid of the policy and the uid of the check it replaces.
	// What the entry does not state comes from the replaced check.
	replacement, err := srv.DataLake.GetQuery(ctx, replacementCheckMrn)
	require.NoError(t, err)
	assert.Equal(t, "true", replacement.Mql)
	assert.Equal(t, "KMS keys must not be publicly accessible", replacement.Title)
	assert.Equal(t, int32(10), replacement.Impact.GetValue().GetValue())

	// It must not take the uid of the replaced check in the uploader's scope:
	// another overlay of the same owner that replaces the same check would
	// then share the query.
	_, err = srv.DataLake.GetQuery(ctx, "//captain.api.mondoo.app/spaces/acme/queries/kms-key-no-public-access")
	assert.Error(t, err, "the replacement took the uid of the replaced check")

	overlayMrn := "//captain.api.mondoo.app/spaces/acme/policies/overlay-test"
	_, err = srv.Assign(ctx, &policy.PolicyAssignment{
		AssetMrn:   "asset1",
		PolicyMrns: []string{overlayMrn},
	})
	require.NoError(t, err)

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn:    "asset1",
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)

	// The replacement runs. The replaced check does not: it is deactivated,
	// and a deactivated check keeps a job with a placeholder query.
	queries := []string{}
	for _, q := range rp.ExecutionJob.Queries {
		queries = append(queries, q.Query)
	}
	assert.ElementsMatch(t, []string{"true", "// Disabled\n\t\tif(false) { return false }"}, queries)

	qrIds := map[string]*policy.ReportingJob{}
	for _, rj := range rp.CollectorJob.ReportingJobs {
		qrIds[rj.QrId] = rj
	}
	require.Contains(t, qrIds, replacementCheckMrn, "the replacement is missing from the resolved policy")
	require.Contains(t, qrIds, baseCheckMrn)
	require.Contains(t, qrIds, "//policy.api.mondoo.app/policies/mondoo-aws-security")
	require.Contains(t, qrIds, overlayMrn)

	// The replacement is a check of the overlay.
	assert.Equal(t, policy.ReportingJob_CHECK, qrIds[replacementCheckMrn].Type)
	assert.Equal(t, []string{qrIds[overlayMrn].Uuid}, qrIds[replacementCheckMrn].Notify)

	require.Len(t, qrIds[baseCheckMrn].ChildJobs, 1)
	for _, impact := range qrIds[baseCheckMrn].ChildJobs {
		assert.Equal(t, policy.ScoringSystem_DISABLED, impact.GetScoring(), "the replaced check still runs")
	}
}

func TestOverlay_CrossScopeAdjustmentOnlyOverride(t *testing.T) {
	ctx := context.Background()
	srv := overlayServices(t)

	_, err := srv.SetBundle(ctx, parseBundle(t, overlayBasePolicy))
	require.NoError(t, err)

	// No mql: the author only wants to change the impact. This used to fail to
	// compile with "query is not implemented", which is what pushed authors
	// into supplying MQL they never wanted.
	_, err = srv.SetBundle(ctx, parseBundle(t, `
owner_mrn: //captain.api.mondoo.app/spaces/acme
policies:
- uid: overlay-impact
  name: Overlay impact only
  version: 1.0.0
  groups:
  - type: import
    policies:
    - mrn: //policy.api.mondoo.app/policies/mondoo-aws-security
  - type: override
    title: lower the impact
    filters: "true"
    checks:
    - uid: kms-key-no-public-access
      action: modify
      impact: 20
`))
	require.NoError(t, err)

	base, err := srv.DataLake.GetQuery(ctx, baseCheckMrn)
	require.NoError(t, err)
	assert.Equal(t, "false", base.Mql)
	assert.Nil(t, base.Impact.GetValue(), "the imported policy's own impact was rewritten")

	overlayMrn := "//captain.api.mondoo.app/spaces/acme/policies/overlay-impact"
	_, err = srv.Assign(ctx, &policy.PolicyAssignment{
		AssetMrn:   "asset-impact",
		PolicyMrns: []string{overlayMrn},
	})
	require.NoError(t, err)

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn:    "asset-impact",
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)

	// The base check still runs its own MQL...
	require.Len(t, rp.ExecutionJob.Queries, 1)
	for _, q := range rp.ExecutionJob.Queries {
		assert.Equal(t, "false", q.Query)
	}

	// ...and the impact the override asked for reaches the check's edge.
	var checkJob *policy.ReportingJob
	for _, rj := range rp.CollectorJob.ReportingJobs {
		if rj.QrId == baseCheckMrn {
			checkJob = rj
		}
	}
	require.NotNil(t, checkJob, "the imported check is missing from the resolved policy")
	var found bool
	for _, impact := range checkJob.ChildJobs {
		if impact.GetValue().GetValue() == 20 {
			found = true
		}
	}
	assert.True(t, found, "the override's impact did not reach the check: %v", checkJob.ChildJobs)
}

func TestOverlay_OverrideTargetingUnknownCheckFails(t *testing.T) {
	ctx := context.Background()
	srv := overlayServices(t)

	_, err := srv.SetBundle(ctx, parseBundle(t, overlayBasePolicy))
	require.NoError(t, err)

	// A typo in the check uid. Nothing owns it, so the override can never do
	// anything - saying so is the whole point.
	_, err = srv.SetBundle(ctx, parseBundle(t, `
owner_mrn: //captain.api.mondoo.app/spaces/acme
policies:
- uid: overlay-typo
  name: Overlay with a typo
  version: 1.0.0
  groups:
  - type: import
    policies:
    - mrn: //policy.api.mondoo.app/policies/mondoo-aws-security
  - type: override
    title: corrected checks
    filters: "true"
    checks:
    - uid: kms-key-no-publik-access
      action: modify
      impact: 20
`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "override targets check 'kms-key-no-publik-access'")
}

// An overlay imports a policy that is not in its own bundle. The existence
// check for that policy used to leave a nil placeholder in the compiled bundle
// map, which then crashed the dependency sort (and, before that, made
// SetBundleMap reject "cannot set query ... as it is not defined").
func TestOverlay_ImportOutsideBundleDoesNotPoisonBundleMap(t *testing.T) {
	ctx := context.Background()
	srv := overlayServices(t)

	_, err := srv.SetBundle(ctx, parseBundle(t, overlayBasePolicy))
	require.NoError(t, err)

	b := parseBundle(t, `
owner_mrn: //captain.api.mondoo.app/spaces/acme
policies:
- uid: overlay-plain-import
  name: Plain import
  version: 1.0.0
  groups:
  - type: import
    policies:
    - mrn: //policy.api.mondoo.app/policies/mondoo-aws-security
`)

	bundleMap, err := b.Compile(ctx, srv.Runtime.Schema(), srv.DataLake)
	require.NoError(t, err)
	for mrn, p := range bundleMap.Policies {
		assert.NotNil(t, p, "nil policy placeholder left in the bundle map for %s", mrn)
	}
	for mrn, q := range bundleMap.Queries {
		assert.NotNil(t, q, "nil query placeholder left in the bundle map for %s", mrn)
	}

	// The whole point: this used to panic, then error.
	_, err = srv.SetBundle(ctx, b)
	require.NoError(t, err)
}

// The shape the issue actually reported: the imported policy expresses the
// check as a parent with per-platform variants, and the override names the
// variant leaf.
func TestOverlay_CrossScopeVariantOverride(t *testing.T) {
	ctx := context.Background()
	srv := overlayServices(t)

	_, err := srv.SetBundle(ctx, parseBundle(t, `
owner_mrn: //policy.api.mondoo.app
policies:
- uid: mondoo-aws-security
  name: Mondoo AWS Security
  version: 1.0.0
  groups:
  - title: kms
    checks:
    - uid: kms-key-no-public-access
queries:
- uid: kms-key-no-public-access
  title: KMS keys must not be publicly accessible
  variants:
  - uid: kms-key-no-public-access-terraform
  - uid: kms-key-no-public-access-aws
- uid: kms-key-no-public-access-terraform
  title: KMS (terraform)
  filters: asset.platform == "terraform-plan"
  mql: "false"
- uid: kms-key-no-public-access-aws
  title: KMS (aws)
  filters: asset.platform == "aws"
  mql: "false"
`))
	require.NoError(t, err)

	_, err = srv.SetBundle(ctx, parseBundle(t, `
owner_mrn: //captain.api.mondoo.app/spaces/acme
policies:
- uid: overlay-variant
  name: Overlay variant
  version: 1.0.0
  groups:
  - type: import
    policies:
    - mrn: //policy.api.mondoo.app/policies/mondoo-aws-security
  - type: override
    title: corrected checks
    filters: asset.platform == "terraform-plan"
    checks:
    - uid: kms-key-no-public-access-terraform
      impact: 10
      action: modify
      mql: "true"
`))
	require.NoError(t, err)

	// the variant the override replaced must keep its own definition upstream
	variant, err := srv.DataLake.GetQuery(ctx, "//policy.api.mondoo.app/queries/kms-key-no-public-access-terraform")
	require.NoError(t, err)
	assert.Equal(t, "false", variant.Mql, "the imported policy's variant was rewritten")

	overlayMrn := "//captain.api.mondoo.app/spaces/acme/policies/overlay-variant"
	_, err = srv.Assign(ctx, &policy.PolicyAssignment{
		AssetMrn:   "asset-variant",
		PolicyMrns: []string{overlayMrn},
	})
	require.NoError(t, err)

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn:    "asset-variant",
		AssetFilters: []*policy.Mquery{{Mql: `asset.platform == "terraform-plan"`}},
	})
	require.NoError(t, err)

	queries := []string{}
	for _, q := range rp.ExecutionJob.Queries {
		queries = append(queries, q.Query)
	}
	assert.ElementsMatch(t, []string{"true", "// Disabled\n\t\tif(false) { return false }"}, queries)

	qrIds := map[string]*policy.ReportingJob{}
	for _, rj := range rp.CollectorJob.ReportingJobs {
		qrIds[rj.QrId] = rj
	}
	// The replacement is a check of the overlay, next to the parent check. The
	// parent check keeps its MRN, and its variant for this platform is
	// deactivated.
	replacementMrn := "//captain.api.mondoo.app/spaces/acme/queries/overlay-variant-kms-key-no-public-access-terraform"
	variantMrn := "//policy.api.mondoo.app/queries/kms-key-no-public-access-terraform"
	require.Contains(t, qrIds, replacementMrn)
	require.Contains(t, qrIds, "//policy.api.mondoo.app/queries/kms-key-no-public-access")
	require.Contains(t, qrIds, variantMrn)
	assert.Equal(t, []string{qrIds[overlayMrn].Uuid}, qrIds[replacementMrn].Notify)

	require.Len(t, qrIds[variantMrn].ChildJobs, 1)
	for _, impact := range qrIds[variantMrn].ChildJobs {
		assert.Equal(t, policy.ScoringSystem_DISABLED, impact.GetScoring(), "the replaced variant still runs")
	}
}

// The docs tell authors to reference content that lives outside the bundle by
// its full MRN. That form has to work: an override naming the check directly is
// a reference just like a uid is, and must not be published as a definition of
// the check it only meant to adjust.
func TestOverlay_ExplicitMrnOverride(t *testing.T) {
	ctx := context.Background()
	srv := overlayServices(t)

	_, err := srv.SetBundle(ctx, parseBundle(t, overlayBasePolicy))
	require.NoError(t, err)

	_, err = srv.SetBundle(ctx, parseBundle(t, `
owner_mrn: //captain.api.mondoo.app/spaces/acme
policies:
- uid: overlay-mrn
  name: Overlay by mrn
  version: 1.0.0
  groups:
  - type: import
    policies:
    - mrn: //policy.api.mondoo.app/policies/mondoo-aws-security
  - type: override
    title: corrected checks
    filters: "true"
    checks:
    - mrn: `+baseCheckMrn+`
      action: modify
      impact: 15
`))
	require.NoError(t, err)

	base, err := srv.DataLake.GetQuery(ctx, baseCheckMrn)
	require.NoError(t, err)
	assert.Equal(t, "false", base.Mql, "the imported policy's check was rewritten")
	assert.Nil(t, base.Impact.GetValue(), "the imported policy's impact was rewritten")

	overlayMrn := "//captain.api.mondoo.app/spaces/acme/policies/overlay-mrn"
	_, err = srv.Assign(ctx, &policy.PolicyAssignment{
		AssetMrn: "asset-mrn-override", PolicyMrns: []string{overlayMrn},
	})
	require.NoError(t, err)

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn: "asset-mrn-override", AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)

	var checkJob *policy.ReportingJob
	for _, rj := range rp.CollectorJob.ReportingJobs {
		if rj.QrId == baseCheckMrn {
			checkJob = rj
		}
	}
	require.NotNil(t, checkJob, "the imported check is missing from the resolved policy")
	var found bool
	for _, impact := range checkJob.ChildJobs {
		if impact.GetValue().GetValue() == 15 {
			found = true
		}
	}
	assert.True(t, found, "the override's impact did not reach the check: %v", checkJob.ChildJobs)
}

// A self-contained bundle has no other scope that could own the check, so a
// typo'd override target is a mistake that can be named without asking the
// Library anything. This is what keeps `cnspec policy lint` - which has no
// Library at all - able to report it.
func TestOverlay_UnresolvableOverrideInSelfContainedBundle(t *testing.T) {
	ctx := context.Background()
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: base-policy
  name: Base
  version: 1.0.0
  groups:
  - title: g
    filters: "true"
    checks:
    - uid: real-check
      title: real
      mql: "true"
- uid: overlay-policy
  name: Overlay
  version: 1.0.0
  groups:
  - type: import
    policies:
    - uid: base-policy
  - type: override
    title: typo
    checks:
    - uid: raal-check
      action: modify
      impact: 90
`)
	// no Library, exactly as the linter compiles
	_, err := b.Compile(ctx, testutils.LinuxMock().Schema(), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "override targets check 'raal-check'")
}

// A replacement deactivates the check it replaces for the whole resolved
// policy. With the base policy assigned next to the overlay, the asset still
// runs the replacement only: the base policy does not bring the replaced check
// back.
func TestOverlay_BasePolicyAlsoAssigned(t *testing.T) {
	ctx := context.Background()
	srv := overlayServices(t)

	_, err := srv.SetBundle(ctx, parseBundle(t, overlayBasePolicy))
	require.NoError(t, err)
	_, err = srv.SetBundle(ctx, parseBundle(t, `
owner_mrn: //captain.api.mondoo.app/spaces/acme
policies:
- uid: overlay-both
  name: Overlay both
  version: 1.0.0
  groups:
  - type: import
    policies:
    - mrn: //policy.api.mondoo.app/policies/mondoo-aws-security
  - type: override
    title: corrected checks
    filters: "true"
    checks:
    - uid: kms-key-no-public-access
      action: modify
      mql: "true"
`))
	require.NoError(t, err)

	_, err = srv.Assign(ctx, &policy.PolicyAssignment{
		AssetMrn: "asset-both",
		PolicyMrns: []string{
			"//policy.api.mondoo.app/policies/mondoo-aws-security",
			"//captain.api.mondoo.app/spaces/acme/policies/overlay-both",
		},
	})
	require.NoError(t, err)

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn: "asset-both", AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)

	queries := []string{}
	for _, q := range rp.ExecutionJob.Queries {
		queries = append(queries, q.Query)
	}
	assert.ElementsMatch(t, []string{"true", "// Disabled\n\t\tif(false) { return false }"}, queries)

	qrIds := map[string]*policy.ReportingJob{}
	for _, rj := range rp.CollectorJob.ReportingJobs {
		qrIds[rj.QrId] = rj
	}
	require.Contains(t, qrIds, "//captain.api.mondoo.app/spaces/acme/queries/overlay-both-kms-key-no-public-access")
	require.Contains(t, qrIds, baseCheckMrn)
	require.Len(t, qrIds[baseCheckMrn].ChildJobs, 1)
	for _, impact := range qrIds[baseCheckMrn].ChildJobs {
		assert.Equal(t, policy.ScoringSystem_DISABLED, impact.GetScoring(), "the base policy brought the replaced check back")
	}
}

// An overlay usually names only a few checks of the policy it imports. The
// other checks of the imported policy run as they are. Each check that runs is
// a child of a policy job: a consumer of the resolved policy uses that link to
// tell a check that belongs to a policy from a query that only feeds one.
func TestOverlay_ImportedChecksWithAndWithoutOverride(t *testing.T) {
	ctx := context.Background()
	srv := overlayServices(t)

	_, err := srv.SetBundle(ctx, parseBundle(t, `
owner_mrn: //policy.api.mondoo.app
policies:
- uid: base
  name: Base
  version: 1.0.0
  groups:
  - title: checks
    filters: "true"
    checks:
    - uid: base-untouched
      title: untouched
      mql: 1 == 1
    - uid: base-modified
      title: modified
      mql: 2 == 2
    - uid: base-deactivated
      title: deactivated
      mql: 3 == 3
    - uid: base-preview
      title: preview
      mql: 4 == 4
`))
	require.NoError(t, err)

	_, err = srv.SetBundle(ctx, parseBundle(t, `
owner_mrn: //captain.api.mondoo.app/spaces/acme
policies:
- uid: overlay
  name: Overlay
  version: 1.0.0
  groups:
  - type: import
    policies:
    - mrn: //policy.api.mondoo.app/policies/base
  - type: override
    title: adjusted checks
    filters: "true"
    checks:
    - uid: base-modified
      action: modify
      mql: 20 == 20
    - uid: base-deactivated
      action: deactivate
    - uid: base-preview
      action: preview
  - title: own checks
    filters: "true"
    checks:
    - uid: own-check
      title: own
      mql: 5 == 5
`))
	require.NoError(t, err)

	baseMrn := "//policy.api.mondoo.app/policies/base"
	overlayMrn := "//captain.api.mondoo.app/spaces/acme/policies/overlay"
	_, err = srv.Assign(ctx, &policy.PolicyAssignment{
		AssetMrn:   "asset1",
		PolicyMrns: []string{overlayMrn},
	})
	require.NoError(t, err)

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn:    "asset1",
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)

	queries := []string{}
	for _, q := range rp.ExecutionJob.Queries {
		queries = append(queries, q.Query)
	}
	assert.Contains(t, queries, "1 == 1", "the untouched check of the imported policy does not run")
	assert.Contains(t, queries, "20 == 20", "the modified check does not run the MQL of the override")
	assert.NotContains(t, queries, "2 == 2", "the modified check runs the MQL of the imported policy")
	assert.Contains(t, queries, "4 == 4", "the preview check does not run")
	assert.Contains(t, queries, "5 == 5", "the overlay's own check does not run")
	assert.NotContains(t, queries, "3 == 3", "the deactivated check runs")

	jobs := map[string]*policy.ReportingJob{}
	for _, rj := range rp.CollectorJob.ReportingJobs {
		jobs[rj.QrId] = rj
	}
	require.Contains(t, jobs, baseMrn)
	require.Contains(t, jobs, overlayMrn)
	assert.Equal(t, policy.ReportingJob_POLICY, jobs[baseMrn].Type)
	assert.Equal(t, policy.ReportingJob_POLICY, jobs[overlayMrn].Type)
	assert.Equal(t, []string{jobs[overlayMrn].Uuid}, jobs[baseMrn].Notify, "the imported policy reports to the overlay")

	untouched := "//policy.api.mondoo.app/queries/base-untouched"
	require.Contains(t, jobs, untouched)
	assert.Equal(t, policy.ReportingJob_CHECK, jobs[untouched].Type)
	assert.Equal(t, []string{jobs[baseMrn].Uuid}, jobs[untouched].Notify)

	modified := "//policy.api.mondoo.app/queries/base-modified"
	require.Contains(t, jobs, modified)
	assert.Equal(t, policy.ReportingJob_CHECK, jobs[modified].Type)
	assert.Equal(t, []string{jobs[baseMrn].Uuid}, jobs[modified].Notify)

	preview := "//policy.api.mondoo.app/queries/base-preview"
	require.Contains(t, jobs, preview)
	assert.Equal(t, policy.ReportingJob_CHECK, jobs[preview].Type)
	assert.Equal(t, []string{jobs[baseMrn].Uuid}, jobs[preview].Notify)
	assert.Equal(t, policy.ScoringSystem_IGNORE_SCORE, jobs[baseMrn].ChildJobs[jobs[preview].Uuid].GetScoring(),
		"a preview check does not count for the score of its policy")

	own := "//captain.api.mondoo.app/spaces/acme/queries/own-check"
	require.Contains(t, jobs, own)
	assert.Equal(t, policy.ReportingJob_CHECK, jobs[own].Type)
	assert.Equal(t, []string{jobs[overlayMrn].Uuid}, jobs[own].Notify)

	// A deactivated check keeps its reporting job. The job does not run the
	// MQL of the check: its only child is a placeholder query, and the edge
	// marks the score as disabled.
	deactivated := "//policy.api.mondoo.app/queries/base-deactivated"
	require.Contains(t, jobs, deactivated)
	assert.Equal(t, []string{jobs[baseMrn].Uuid}, jobs[deactivated].Notify)
	require.Len(t, jobs[deactivated].ChildJobs, 1)
	for _, impact := range jobs[deactivated].ChildJobs {
		assert.Equal(t, policy.ScoringSystem_DISABLED, impact.GetScoring())
	}
}

// Two policies of one owner that replace the query of the same check define two
// checks. Each one runs its own query, and neither overwrites the other.
func TestOverlay_TwoOverlaysReplaceTheSameCheck(t *testing.T) {
	ctx := context.Background()
	srv := overlayServices(t)

	_, err := srv.SetBundle(ctx, parseBundle(t, overlayBasePolicy))
	require.NoError(t, err)
	_, err = srv.SetBundle(ctx, parseBundle(t, `
owner_mrn: //captain.api.mondoo.app/spaces/acme
policies:
- uid: overlay-one
  name: Overlay one
  version: 1.0.0
  groups:
  - type: import
    policies:
    - mrn: //policy.api.mondoo.app/policies/mondoo-aws-security
  - type: override
    filters: "true"
    checks:
    - uid: kms-key-no-public-access
      action: modify
      mql: 1 == 1
`))
	require.NoError(t, err)
	_, err = srv.SetBundle(ctx, parseBundle(t, `
owner_mrn: //captain.api.mondoo.app/spaces/acme
policies:
- uid: overlay-two
  name: Overlay two
  version: 1.0.0
  groups:
  - type: import
    policies:
    - mrn: //policy.api.mondoo.app/policies/mondoo-aws-security
  - type: override
    filters: "true"
    checks:
    - uid: kms-key-no-public-access
      action: modify
      mql: 2 == 2
`))
	require.NoError(t, err)

	one, err := srv.DataLake.GetQuery(ctx, "//captain.api.mondoo.app/spaces/acme/queries/overlay-one-kms-key-no-public-access")
	require.NoError(t, err)
	assert.Equal(t, "1 == 1", one.Mql)
	two, err := srv.DataLake.GetQuery(ctx, "//captain.api.mondoo.app/spaces/acme/queries/overlay-two-kms-key-no-public-access")
	require.NoError(t, err)
	assert.Equal(t, "2 == 2", two.Mql)

	_, err = srv.Assign(ctx, &policy.PolicyAssignment{
		AssetMrn: "asset-two-overlays",
		PolicyMrns: []string{
			"//captain.api.mondoo.app/spaces/acme/policies/overlay-one",
			"//captain.api.mondoo.app/spaces/acme/policies/overlay-two",
		},
	})
	require.NoError(t, err)

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn: "asset-two-overlays", AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)

	queries := []string{}
	for _, q := range rp.ExecutionJob.Queries {
		queries = append(queries, q.Query)
	}
	assert.ElementsMatch(t, []string{"1 == 1", "2 == 2", "// Disabled\n\t\tif(false) { return false }"}, queries)
}

// A house standard on top of a policy of another owner, with every kind of
// entry in one policy: a check made stricter (title, query and impact), a
// check set to preview, a check deactivated, and a check of its own that is
// defined in the queries of the bundle. The imported policy is not assigned.
func TestOverlay_HouseStandard(t *testing.T) {
	ctx := context.Background()
	srv := overlayServices(t)

	_, err := srv.SetBundle(ctx, parseBundle(t, `
owner_mrn: //policy.api.mondoo.app
policies:
- uid: web-server-security
  name: Web Server Security
  version: 1.0.0
  scoring_system: highest impact
  groups:
  - title: TLS and hardening
    filters: "true"
    checks:
    - uid: web-server-security-tls-minimum-version-is-1-2-or-higher
      title: Ensure the minimum TLS version is 1.2 or higher
      mql: 12 >= 12
      impact: 70
    - uid: web-server-security-server-tokens-are-hidden
      title: Ensure server tokens are hidden
      mql: 20 == 21
      impact: 30
    - uid: web-server-security-access-log-is-enabled
      title: Ensure the access log is enabled
      mql: 30 == 31
      impact: 60
    - uid: web-server-security-directory-listing-is-disabled
      title: Ensure directory listing is disabled
      mql: 40 == 41
      impact: 100
    - uid: web-server-security-hsts-header-is-set
      title: Ensure the HSTS header is set
      mql: 50 == 50
      impact: 100
`))
	require.NoError(t, err)

	_, err = srv.SetBundle(ctx, parseBundle(t, `
owner_mrn: //captain.api.mondoo.app/spaces/acme
policies:
- uid: acme-web-baseline
  name: Acme Web Baseline (overlay on Web Server Security)
  version: 1.0.0
  scoring_system: highest impact
  groups:
  - type: import
    policies:
    - mrn: //policy.api.mondoo.app/policies/web-server-security
  - type: override
    title: House standard for TLS
    filters: "true"
    checks:
    - uid: web-server-security-tls-minimum-version-is-1-2-or-higher
      title: Ensure the minimum TLS version is 1.3
      action: modify
      mql: 12 >= 13
      impact: 95
    - uid: web-server-security-server-tokens-are-hidden
      action: preview
    - uid: web-server-security-access-log-is-enabled
      action: deactivate
  - title: Additional house requirements
    filters: "true"
    checks:
    - uid: acme-web-baseline-no-default-site
queries:
- uid: acme-web-baseline-no-default-site
  title: Ensure the default site is removed
  impact: 80
  mql: 60 == 60
`))
	require.NoError(t, err)

	baseMrn := "//policy.api.mondoo.app/policies/web-server-security"
	overlayMrn := "//captain.api.mondoo.app/spaces/acme/policies/acme-web-baseline"
	tlsBase := "//policy.api.mondoo.app/queries/web-server-security-tls-minimum-version-is-1-2-or-higher"
	tlsStricter := "//captain.api.mondoo.app/spaces/acme/queries/acme-web-baseline-web-server-security-tls-minimum-version-is-1-2-or-higher"
	tokens := "//policy.api.mondoo.app/queries/web-server-security-server-tokens-are-hidden"
	accessLog := "//policy.api.mondoo.app/queries/web-server-security-access-log-is-enabled"
	listing := "//policy.api.mondoo.app/queries/web-server-security-directory-listing-is-disabled"
	hsts := "//policy.api.mondoo.app/queries/web-server-security-hsts-header-is-set"
	defaultSite := "//captain.api.mondoo.app/spaces/acme/queries/acme-web-baseline-no-default-site"

	// The stricter check is a check of the overlay with the title, the query
	// and the impact that the overlay states. The imported check keeps its own.
	stricter, err := srv.DataLake.GetQuery(ctx, tlsStricter)
	require.NoError(t, err)
	assert.Equal(t, "Ensure the minimum TLS version is 1.3", stricter.Title)
	assert.Equal(t, "12 >= 13", stricter.Mql)
	assert.Equal(t, int32(95), stricter.Impact.GetValue().GetValue())

	imported, err := srv.DataLake.GetQuery(ctx, tlsBase)
	require.NoError(t, err)
	assert.Equal(t, "Ensure the minimum TLS version is 1.2 or higher", imported.Title)
	assert.Equal(t, "12 >= 12", imported.Mql)
	assert.Equal(t, int32(70), imported.Impact.GetValue().GetValue())

	// The entries that state only an action define no check: the overlay
	// previews and deactivates the imported checks themselves.
	_, err = srv.DataLake.GetQuery(ctx, "//captain.api.mondoo.app/spaces/acme/queries/acme-web-baseline-web-server-security-server-tokens-are-hidden")
	assert.Error(t, err, "the preview entry defined a check")
	_, err = srv.DataLake.GetQuery(ctx, "//captain.api.mondoo.app/spaces/acme/queries/acme-web-baseline-web-server-security-access-log-is-enabled")
	assert.Error(t, err, "the deactivate entry defined a check")

	_, err = srv.Assign(ctx, &policy.PolicyAssignment{
		AssetMrn:   "asset-house-standard",
		PolicyMrns: []string{overlayMrn},
	})
	require.NoError(t, err)

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn:    "asset-house-standard",
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)

	queries := []string{}
	for _, q := range rp.ExecutionJob.Queries {
		queries = append(queries, q.Query)
	}
	assert.ElementsMatch(t, []string{
		"12 >= 13",
		"20 == 21",
		"40 == 41",
		"50 == 50",
		"60 == 60",
		"// Disabled\n\t\tif(false) { return false }",
	}, queries)

	jobs := map[string]*policy.ReportingJob{}
	for _, rj := range rp.CollectorJob.ReportingJobs {
		jobs[rj.QrId] = rj
	}
	require.Contains(t, jobs, baseMrn)
	require.Contains(t, jobs, overlayMrn)
	require.Contains(t, jobs, tlsStricter)
	require.Contains(t, jobs, tlsBase)
	require.Contains(t, jobs, tokens)
	require.Contains(t, jobs, accessLog)
	require.Contains(t, jobs, listing)
	require.Contains(t, jobs, hsts)
	require.Contains(t, jobs, defaultSite)

	// The stricter check and the check of its own report to the overlay.
	assert.Equal(t, policy.ReportingJob_CHECK, jobs[tlsStricter].Type)
	assert.Equal(t, []string{jobs[overlayMrn].Uuid}, jobs[tlsStricter].Notify)
	assert.Equal(t, int32(95), jobs[overlayMrn].ChildJobs[jobs[tlsStricter].Uuid].GetValue().GetValue())
	assert.Equal(t, policy.ReportingJob_CHECK, jobs[defaultSite].Type)
	assert.Equal(t, []string{jobs[overlayMrn].Uuid}, jobs[defaultSite].Notify)
	assert.Equal(t, int32(80), jobs[overlayMrn].ChildJobs[jobs[defaultSite].Uuid].GetValue().GetValue())

	// The checks that the overlay does not name report to the imported policy.
	assert.Equal(t, []string{jobs[baseMrn].Uuid}, jobs[listing].Notify)
	assert.Equal(t, int32(100), jobs[baseMrn].ChildJobs[jobs[listing].Uuid].GetValue().GetValue())
	assert.Equal(t, []string{jobs[baseMrn].Uuid}, jobs[hsts].Notify)

	// The preview check runs and does not count for the score.
	assert.Equal(t, []string{jobs[baseMrn].Uuid}, jobs[tokens].Notify)
	assert.Equal(t, policy.ScoringSystem_IGNORE_SCORE, jobs[baseMrn].ChildJobs[jobs[tokens].Uuid].GetScoring())

	// The deactivated check, and the imported check that the overlay made
	// stricter, do not run.
	require.Len(t, jobs[accessLog].ChildJobs, 1)
	for _, impact := range jobs[accessLog].ChildJobs {
		assert.Equal(t, policy.ScoringSystem_DISABLED, impact.GetScoring())
	}
	require.Len(t, jobs[tlsBase].ChildJobs, 1)
	for _, impact := range jobs[tlsBase].ChildJobs {
		assert.Equal(t, policy.ScoringSystem_DISABLED, impact.GetScoring())
	}
}
