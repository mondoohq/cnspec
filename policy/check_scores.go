// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

// ExceptedQrIds returns the query and policy ids that an exception, an ignore
// or a disable takes out of scoring: every reporting job whose every path from
// the root crosses an IGNORE_SCORE or DISABLED edge. The edge can sit on the
// job itself, as with a check-level preview, or anywhere above it, as with a
// policy set to preview as a whole, whose edge sits on policy -> parent and
// not on its checks. A job that is also reachable over a path with no such
// edge is not excepted: a check that a preview policy and a scored policy both
// include still counts. Reporters list these checks as exceptions rather than
// as findings.
func (rp *ResolvedPolicy) ExceptedQrIds() map[string]struct{} {
	if rp == nil || rp.CollectorJob == nil {
		return nil
	}
	jobs := rp.CollectorJob.ReportingJobs

	roots := []string{rp.ReportingJobUuid}
	if _, ok := jobs[rp.ReportingJobUuid]; !ok {
		// Without a known root, start from every job that is no job's child.
		// Starting nowhere would drop every exception, check-level ones
		// included.
		hasParent := map[string]struct{}{}
		for _, rj := range jobs {
			for childUuid := range rj.ChildJobs {
				hasParent[childUuid] = struct{}{}
			}
		}
		roots = roots[:0]
		for uuid := range jobs {
			if _, ok := hasParent[uuid]; !ok {
				roots = append(roots, uuid)
			}
		}
	}

	reached := map[string]struct{}{}
	// live holds the jobs reachable over at least one path that crosses no
	// IGNORE_SCORE or DISABLED edge.
	live := map[string]struct{}{}

	// Each job is descended at most twice: when it is first reached, and
	// again if a later path is the first live one to reach it, so that its
	// children become live too.
	var visit func(uuid string, isLive bool)
	visit = func(uuid string, isLive bool) {
		_, wasReached := reached[uuid]
		_, wasLive := live[uuid]
		if wasLive || (wasReached && !isLive) {
			return
		}
		reached[uuid] = struct{}{}
		if isLive {
			live[uuid] = struct{}{}
		}

		rj, ok := jobs[uuid]
		if !ok {
			return
		}
		for childUuid, impact := range rj.ChildJobs {
			childIsLive := isLive
			if impact != nil && (impact.Scoring == ScoringSystem_IGNORE_SCORE ||
				impact.Scoring == ScoringSystem_DISABLED) {
				childIsLive = false
			}
			visit(childUuid, childIsLive)
		}
	}
	for _, root := range roots {
		visit(root, true)
	}

	exceptions := map[string]struct{}{}
	for uuid := range reached {
		if _, ok := live[uuid]; ok {
			continue
		}
		if rj, ok := jobs[uuid]; ok {
			exceptions[rj.QrId] = struct{}{}
		}
	}
	return exceptions
}

// WorstCheckScore is the lowest rated score among the checks in report: the
// worst finding on the asset. A check's score is kept under its MRN with the
// check's impact already applied, so a failing check with impact 80 reads as
// risk 80 here, the same risk the reporters print for it.
//
// Excepted checks (see ExceptedQrIds) are left out, and so is every result
// that is not a rated ScoreType_Result: a check that errored, was skipped, or
// has not finished has no measured risk. It returns nil when no check was
// rated.
func WorstCheckScore(resolved *ResolvedPolicy, report *Report) *Score {
	if resolved == nil || resolved.CollectorJob == nil || report == nil {
		return nil
	}

	excepted := resolved.ExceptedQrIds()
	var worst *Score
	for _, rj := range resolved.CollectorJob.ReportingJobs {
		if rj.Type != ReportingJob_CHECK && rj.Type != ReportingJob_CHECK_AND_DATA_QUERY {
			continue
		}
		if _, ok := excepted[rj.QrId]; ok {
			continue
		}
		score := report.Scores[rj.QrId]
		if score == nil || score.Type != ScoreType_Result || score.Rating() == ScoreRating_unrated {
			continue
		}
		if worst == nil || score.Value < worst.Value {
			worst = score
		}
	}
	return worst
}
