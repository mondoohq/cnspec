// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reportdoc

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy"
)

// exceptionGraph is a resolved policy for one asset:
//
//	root -> asset policy -> scored   (no edge impact)
//	                     -> preview  (ignore score: action preview on the check)
//	                     -> ignored  (ignore score: a group of type ignored)
//	                     -> accepted (ignore score: a risk-accepted exception from config)
//	     -> preview policy (ignore score: action preview on the policy ref)
//	        -> in preview policy (no edge impact)
//	        -> shared            (no edge impact)
//	     -> scored policy (no edge impact)
//	        -> shared            (no edge impact)
//
// The preview check also has the code id job under it, behind the
// ignore-score edge the resolver puts on code id -> check.
func exceptionGraph() *policy.ResolvedPolicy {
	ignore := func() *policy.Impact {
		return &policy.Impact{Scoring: policy.ScoringSystem_IGNORE_SCORE, Action: policy.Action_IGNORE}
	}
	jobs := map[string]*policy.ReportingJob{
		"root":          {Uuid: "root", QrId: "root", Type: policy.ReportingJob_POLICY, ChildJobs: map[string]*policy.Impact{"asset": nil, "previewPolicy": ignore(), "scoredPolicy": nil}},
		"asset":         {Uuid: "asset", QrId: "//policies/asset", Type: policy.ReportingJob_POLICY, ChildJobs: map[string]*policy.Impact{"scored": nil, "preview": ignore(), "ignored": ignore(), "accepted": ignore()}},
		"previewPolicy": {Uuid: "previewPolicy", QrId: "//policies/preview", Type: policy.ReportingJob_POLICY, ChildJobs: map[string]*policy.Impact{"inPreviewPolicy": nil, "shared": nil}},
		"scoredPolicy":  {Uuid: "scoredPolicy", QrId: "//policies/scored", Type: policy.ReportingJob_POLICY, ChildJobs: map[string]*policy.Impact{"shared": nil}},

		"scored":          {Uuid: "scored", QrId: "//checks/scored", Type: policy.ReportingJob_CHECK},
		"preview":         {Uuid: "preview", QrId: "//checks/preview", Type: policy.ReportingJob_CHECK, ChildJobs: map[string]*policy.Impact{"previewCode": ignore()}},
		"previewCode":     {Uuid: "previewCode", QrId: "preview-code-id", Type: policy.ReportingJob_EXECUTION_QUERY},
		"ignored":         {Uuid: "ignored", QrId: "//checks/ignored", Type: policy.ReportingJob_CHECK},
		"accepted":        {Uuid: "accepted", QrId: "//checks/accepted", Type: policy.ReportingJob_CHECK},
		"inPreviewPolicy": {Uuid: "inPreviewPolicy", QrId: "//checks/in-preview-policy", Type: policy.ReportingJob_CHECK},
		"shared":          {Uuid: "shared", QrId: "//checks/shared", Type: policy.ReportingJob_CHECK},
	}
	for uuid, rj := range jobs {
		for child := range rj.ChildJobs {
			jobs[child].Notify = append(jobs[child].Notify, uuid)
		}
	}
	return &policy.ResolvedPolicy{ReportingJobUuid: "root", CollectorJob: &policy.CollectorJob{ReportingJobs: jobs}}
}

// exceptionBundle is the bundle behind exceptionGraph: the overrides that put
// each ignore-score edge there.
func exceptionBundle() *policy.Bundle {
	return &policy.Bundle{Policies: []*policy.Policy{{
		Mrn: "//policies/asset",
		Groups: []*policy.PolicyGroup{
			{Checks: []*policy.Mquery{{Mrn: "//checks/scored"}, {Mrn: "//checks/preview"}, {Mrn: "//checks/ignored"}, {Mrn: "//checks/accepted"}}},
			{Type: policy.GroupType_OVERRIDE, Checks: []*policy.Mquery{{Mrn: "//checks/preview", Action: policy.Action_IGNORE}}},
			{Type: policy.GroupType_IGNORED, Checks: []*policy.Mquery{{Mrn: "//checks/ignored"}}},
			// The group cnspec adds for an exception read from config.
			{Uid: "exception-k1", Type: policy.GroupType_IGNORED, Checks: []*policy.Mquery{{Mrn: "//checks/accepted"}}},
			{Policies: []*policy.PolicyRef{{Mrn: "//policies/preview", Action: policy.Action_IGNORE}, {Mrn: "//policies/scored"}}},
		},
	}}}
}

func exceptionDecisions(outcome policy.ExceptionOutcome) map[string]*policy.ExceptionDecisions {
	return map[string]*policy.ExceptionDecisions{"//assets/a": {Items: []*policy.ExceptionDecision{{
		Outcome: outcome,
		Entry:   &policy.ExceptionEntry{Key: "k1", CheckMrn: "//checks/accepted", Action: policy.ExceptionAction_EXCEPTION_ACTION_RISK_ACCEPTED},
	}}}}
}

func TestAssetExceptions(t *testing.T) {
	r := &policy.ReportCollection{
		Bundle:             exceptionBundle(),
		ResolvedPolicies:   map[string]*policy.ResolvedPolicy{"//assets/a": exceptionGraph()},
		ExceptionDecisions: exceptionDecisions(policy.ExceptionOutcome_EXCEPTION_OUTCOME_APPLIED),
	}

	got := AssetExceptions(r, "//assets/a")
	assert.Equal(t, map[string]Exception{
		// action: preview on the check
		"//checks/preview": ExceptionPreview,
		"preview-code-id":  ExceptionPreview,
		// action: preview on the policy ref, one level above the check
		"//policies/preview":         ExceptionPreview,
		"//checks/in-preview-policy": ExceptionPreview,
		// a group of type ignored, the way an upstream sends an exception
		"//checks/ignored": ExceptionIgnored,
		// an exception from config names its action, not the group it became
		"//checks/accepted": ExceptionRiskAccepted,
	}, got, "the scored checks, the shared one included, are not excepted")

	// The keys are the set ExceptedQrIds returns, so a reporter can swap one
	// for the other.
	excepted := r.ResolvedPolicies["//assets/a"].ExceptedQrIds()
	assert.Len(t, got, len(excepted))
	for id := range excepted {
		assert.Contains(t, got, id)
	}
}

// Only an exception that is in effect names the check's exception. One that
// awaits approval has no group in the bundle and did not except the check; a
// check excepted otherwise keeps that reason.
func TestAssetExceptions_DecisionNotInEffect(t *testing.T) {
	bundle := exceptionBundle()
	// The pending exception covers a check that is in preview anyway.
	decisions := exceptionDecisions(policy.ExceptionOutcome_EXCEPTION_OUTCOME_PENDING)
	decisions["//assets/a"].Items[0].Entry.CheckMrn = "//checks/preview"

	r := &policy.ReportCollection{
		Bundle:             bundle,
		ResolvedPolicies:   map[string]*policy.ResolvedPolicy{"//assets/a": exceptionGraph()},
		ExceptionDecisions: decisions,
	}
	got := AssetExceptions(r, "//assets/a")
	assert.Equal(t, ExceptionPreview, got["//checks/preview"])
	// Without its decision, the config exception's group reads as what it is
	// in the bundle: a group of type ignored.
	assert.Equal(t, ExceptionIgnored, got["//checks/accepted"])
}

// A report without a bundle still says which checks are excepted; it cannot
// say why.
func TestAssetExceptions_NoBundle(t *testing.T) {
	r := &policy.ReportCollection{
		ResolvedPolicies: map[string]*policy.ResolvedPolicy{"//assets/a": exceptionGraph()},
	}
	got := AssetExceptions(r, "//assets/a")
	assert.Len(t, got, 6)
	for id, reason := range got {
		assert.Equal(t, ExceptionUnknown, reason, id)
	}
}

func TestAssetExceptions_MissingInputs(t *testing.T) {
	assert.Empty(t, AssetExceptions(nil, "//assets/a"))
	assert.Empty(t, AssetExceptions(&policy.ReportCollection{}, "//assets/a"))
}

// A check excepted over two paths for two reasons reports the stronger one:
// an exception someone filed for the check says more about it than the
// preview of the policy it sits in.
func TestAssetExceptions_StrongestReasonWins(t *testing.T) {
	resolved := exceptionGraph()
	jobs := resolved.CollectorJob.ReportingJobs
	// //checks/accepted also sits in the preview policy.
	jobs["previewPolicy"].ChildJobs["accepted"] = nil
	jobs["accepted"].Notify = append(jobs["accepted"].Notify, "previewPolicy")

	r := &policy.ReportCollection{
		Bundle:             exceptionBundle(),
		ResolvedPolicies:   map[string]*policy.ResolvedPolicy{"//assets/a": resolved},
		ExceptionDecisions: exceptionDecisions(policy.ExceptionOutcome_EXCEPTION_OUTCOME_APPLIED),
	}
	assert.Equal(t, ExceptionRiskAccepted, AssetExceptions(r, "//assets/a")["//checks/accepted"])
}
