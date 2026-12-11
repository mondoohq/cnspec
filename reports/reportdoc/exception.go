// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reportdoc

import "go.mondoo.com/cnspec/policy"

// Exception is why cnspec excepts a check from scoring and from
// --risk-threshold. Every format writes it with the same words, so a check
// shows as preview in each of them.
type Exception string

const (
	// ExceptionUnknown is an excepted check whose report does not say why,
	// such as one without its bundle.
	ExceptionUnknown Exception = ""
	// ExceptionPreview is a check in preview: `action: preview` on the check,
	// or on a policy that includes it.
	ExceptionPreview Exception = "preview"
	// ExceptionIgnored is a check in a policy group of type ignored. This is
	// how an upstream sends the exceptions it holds, so it is not preview.
	ExceptionIgnored Exception = "ignored"
	// The exceptions read from config files (ADR-0006) are named by their
	// action.
	ExceptionRiskAccepted  Exception = "risk-accepted"
	ExceptionFalsePositive Exception = "false-positive"
	ExceptionWorkaround    Exception = "workaround"
	ExceptionDisabled      Exception = "disabled"
)

// rank orders the reasons a check can be excepted for, for a check excepted
// for more than one: the most specific one wins. An exception filed for the
// check says more about it than a group that ignores it, and both say more
// than the preview of the policy it is in.
func (e Exception) rank() int {
	switch e {
	case ExceptionRiskAccepted, ExceptionFalsePositive, ExceptionWorkaround:
		return 5
	case ExceptionDisabled:
		return 4
	case ExceptionIgnored:
		return 3
	case ExceptionPreview:
		return 2
	default:
		return 1
	}
}

// AssetExceptions returns why each excepted reporting job of an asset is
// excepted, keyed by QrId. Its keys are exactly policy.ResolvedPolicy's
// ExceptedQrIds, so a reporter that needs the reason reads this instead.
//
// The resolved policy cannot say why on its own: a preview, a group of type
// ignored and an exception from config all become the same ignore-score edge.
// So each excepted job is walked up its notify links to the nearest such edge
// on every path, and the reason for that edge is read from what put it
// there: an exception from config that is in effect for the asset, or the
// bundle's group entry for the check or policy below the edge.
func AssetExceptions(r *policy.ReportCollection, assetMrn string) map[string]Exception {
	resolved := r.GetResolvedPolicies()[assetMrn]
	excepted := resolved.ExceptedQrIds()
	if len(excepted) == 0 {
		return nil
	}

	reasons := exceptionSources(r.GetBundle(), r.GetExceptionDecisions()[assetMrn])
	jobs := resolved.CollectorJob.ReportingJobs
	memo := map[string]Exception{}
	visiting := map[string]bool{}

	// above is the reason the nearest excepting edges above rj give, over
	// every path to the root. It is false when no path has such an edge.
	var above func(rj *policy.ReportingJob) (Exception, bool)
	above = func(rj *policy.ReportingJob) (Exception, bool) {
		if e, ok := memo[rj.Uuid]; ok {
			return e, true
		}
		if visiting[rj.Uuid] {
			return ExceptionUnknown, false
		}
		visiting[rj.Uuid] = true
		defer delete(visiting, rj.Uuid)

		best, found := ExceptionUnknown, false
		for _, parentUuid := range rj.Notify {
			parent, ok := jobs[parentUuid]
			if !ok {
				continue
			}
			var e Exception
			switch parent.ChildJobs[rj.Uuid].GetScoring() {
			case policy.ScoringSystem_DISABLED:
				e = ExceptionDisabled
			case policy.ScoringSystem_IGNORE_SCORE:
				// The edge is the check's or the policy's own, except under a
				// check, where the resolver puts the check's ignore-score
				// impact on the code id -> check edge too.
				if e, ok = reasons[rj.QrId]; !ok {
					e = reasons[parent.QrId]
				}
			default:
				if e, ok = above(parent); !ok {
					continue
				}
			}
			if !found || e.rank() > best.rank() {
				best, found = e, true
			}
		}
		if found {
			memo[rj.Uuid] = best
		}
		return best, found
	}

	res := make(map[string]Exception, len(excepted))
	for _, rj := range jobs {
		if _, ok := excepted[rj.QrId]; !ok {
			continue
		}
		e, _ := above(rj)
		if prev, ok := res[rj.QrId]; !ok || e.rank() > prev.rank() {
			res[rj.QrId] = e
		}
	}
	return res
}

// exceptionSources is what the bundle and the asset's exceptions from config
// say about each check or policy MRN that they except.
func exceptionSources(bundle *policy.Bundle, decisions *policy.ExceptionDecisions) map[string]Exception {
	res := map[string]Exception{}
	add := func(mrn string, e Exception) {
		if mrn == "" {
			return
		}
		if prev, ok := res[mrn]; !ok || e.rank() > prev.rank() {
			res[mrn] = e
		}
	}

	for _, p := range bundle.GetPolicies() {
		for _, g := range p.Groups {
			entry := func(mrn string, action policy.Action, impact *policy.Impact) {
				switch {
				case g.Type == policy.GroupType_IGNORED:
					add(mrn, ExceptionIgnored)
				case g.Type == policy.GroupType_DISABLE:
					add(mrn, ExceptionDisabled)
				case action == policy.Action_IGNORE || impact.GetScoring() == policy.ScoringSystem_IGNORE_SCORE:
					// `action: preview` reads as Action_IGNORE.
					add(mrn, ExceptionPreview)
				}
			}
			for _, c := range g.Checks {
				entry(c.Mrn, c.Action, c.Impact)
			}
			for _, pRef := range g.Policies {
				entry(pRef.Mrn, pRef.Action, pRef.Impact)
			}
		}
	}

	for _, d := range decisions.GetItems() {
		switch d.Outcome {
		case policy.ExceptionOutcome_EXCEPTION_OUTCOME_APPLIED,
			policy.ExceptionOutcome_EXCEPTION_OUTCOME_ACCEPTED,
			policy.ExceptionOutcome_EXCEPTION_OUTCOME_AUTO_ACCEPTED:
		default:
			continue
		}
		switch d.GetEntry().GetAction() {
		case policy.ExceptionAction_EXCEPTION_ACTION_RISK_ACCEPTED:
			add(d.Entry.CheckMrn, ExceptionRiskAccepted)
		case policy.ExceptionAction_EXCEPTION_ACTION_FALSE_POSITIVE:
			add(d.Entry.CheckMrn, ExceptionFalsePositive)
		case policy.ExceptionAction_EXCEPTION_ACTION_WORKAROUND:
			add(d.Entry.CheckMrn, ExceptionWorkaround)
		case policy.ExceptionAction_EXCEPTION_ACTION_DISABLE:
			add(d.Entry.CheckMrn, ExceptionDisabled)
		}
	}
	return res
}
