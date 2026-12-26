// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"slices"

	"github.com/cockroachdb/errors"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/types"
)

// WithDataQueries cycles through all data queries of the resolved policy and calls the given function
func (x *ResolvedPolicy) WithDataQueries(f func(id string, query *ExecutionQuery)) {
	for id, query := range x.ExecutionJob.Queries {
		// we don't care about scoring queries
		if _, ok := x.CollectorJob.ReportingQueries[id]; ok {
			continue
		}

		f(id, query)
	}
}

// reportingJobsBaseChecksum is what the uuids of all reporting jobs of a
// resolved policy start from
func reportingJobsBaseChecksum(graphExecutionChecksum, filtersChecksum string) string {
	return checksumStrings(graphExecutionChecksum, filtersChecksum, "v2")
}

// ExecutedCodeID returns the code id under which the query ran in this resolved
// policy. Its result, its code and its reporting query are stored under this id.
//
// It is the code id of the query, unless another query of the resolved policy
// has the same code with other property values. Use it instead of query.CodeId
// for everything that is looked up in a resolved policy or a report.
func (r *ResolvedPolicy) ExecutedCodeID(query *Mquery) string {
	jobs := r.GetCollectorJob().GetReportingJobs()
	uuid := checksumStrings(reportingJobsBaseChecksum(r.GetGraphExecutionChecksum(), r.GetFiltersChecksum()), query.GetMrn())
	// a query has at most one child that is an enabled execution query, so the
	// order in which the map is read does not matter
	for child, impact := range jobs[uuid].GetChildJobs() {
		// a disabled query is connected to a stand-in
		if impact.GetScoring() == ScoringSystem_DISABLED {
			continue
		}
		if job := jobs[child]; job.GetType() == ReportingJob_EXECUTION_QUERY {
			return job.QrId
		}
	}
	return query.GetCodeId()
}

// GroupByExecutedCodeID regroups queries, which are listed by their own code id,
// by the code id they ran with (see ExecutedCodeID).
func (r *ResolvedPolicy) GroupByExecutedCodeID(queries map[string][]*Mquery) map[string][]*Mquery {
	res := make(map[string][]*Mquery, len(queries))
	for id, list := range queries {
		for _, query := range list {
			executed := id
			if query.GetCodeId() != "" {
				executed = r.ExecutedCodeID(query)
			}
			res[executed] = append(res[executed], query)
		}
	}
	return res
}

// TODO: attach to ResolvedPolicy
func (r *ResolvedPolicy) GetCodeBundle(query *Mquery) *llx.CodeBundle {
	executionQuery := r.ExecutionJob.Queries[r.ExecutedCodeID(query)]
	return executionQuery.GetCode()
}

// WithDataQueries cycles through all data queries of the resolved policy and calls the given function
func (x *ResolvedPolicy) NumDataQueries() int {
	numDataQueries := 0
	for id := range x.ExecutionJob.Queries {
		// we don't care about scoring queries
		if _, ok := x.CollectorJob.ReportingQueries[id]; ok {
			continue
		}
		numDataQueries++
	}
	return numDataQueries
}

// RootBundlePolicies retrieves the top policies from the resolved policy based on a given
// bundle. Typically, this would be the asset, if it is in the bundle. Otherwise,
// it may be whatever first policies show up in the bundle.
func (x *ResolvedPolicy) RootBundlePolicies(bundle *PolicyBundleMap, assetMrn string) ([]*Policy, error) {
	if p := bundle.Policies[assetMrn]; p != nil {
		return []*Policy{p}, nil
	}

	// if we can't find the asset, we look for the first working policy instead
	startJob := x.ReportingJobUuid
	if startJob == "" {
		return nil, errors.New("cannot find the primary policy")
	}

	jobs := []string{startJob}
	res := []*Policy{}
	for i := 0; i < len(jobs); i++ {
		job := x.CollectorJob.ReportingJobs[jobs[i]]
		if job == nil {
			return nil, errors.New("cannot find jobs in resolved policy to get policies")
		}

		p, ok := bundle.Policies[job.QrId]
		if ok {
			res = append(res, p)
		} else {
			for j := range job.ChildJobs {
				jobs = append(jobs, j)
			}
		}
	}

	if len(res) == 0 {
		return nil, errors.New("cannot find any primary policies")
	}

	return res, nil
}

// EnumerateQueryResources lists all resources used in a query
func (x *ResolvedPolicy) EnumerateQueryResources() map[string][]string {
	if x == nil || x.ExecutionJob == nil || x.CollectorJob == nil {
		return nil
	}

	res := map[string][]string{}

	for csum, query := range x.ExecutionJob.Queries {
		names := map[string]struct{}{}
		if query.Code == nil || query.Code.CodeV2 == nil {
			continue
		}

		for bi := range query.Code.CodeV2.Blocks {
			block := query.Code.CodeV2.Blocks[bi]
			for ci := range block.Chunks {
				chunk := block.Chunks[ci]
				if chunk.Call != llx.Chunk_FUNCTION {
					continue
				}
				if chunk.Function == nil || chunk.Function.Binding == 0 {
					names[chunk.Id] = struct{}{}
					continue
				}
				rt := types.Type(chunk.Function.Type)
				if rt != "" && rt.IsResource() {
					names[rt.ResourceName()] = struct{}{}
				}
			}
		}

		for name := range names {
			res[name] = append(res[name], csum)
		}
	}

	return res
}

// HasFeature checks if the resolved policy indicates if certain features
// should be supported on the execution and collection of it
func (r *ResolvedPolicy) HasFeature(feature ServerFeature) bool {
	return slices.Contains(r.Features, feature)
}
