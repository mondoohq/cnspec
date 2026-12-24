// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cockroachdb/errors"
	"github.com/rs/zerolog/log"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
)

// buildResolvedPolicy builds a resolved policy from a bundle
func buildResolvedPolicy(ctx context.Context, bundleMrn string, bundle *Bundle, assetFilters []*Mquery, now time.Time, compilerConf mqlc.CompilerConfig) (*ResolvedPolicy, error) {
	bundleMap := bundle.ToMap()
	assetFilterMap := make(map[string]struct{}, len(assetFilters))
	for _, f := range assetFilters {
		assetFilterMap[f.CodeId] = struct{}{}
	}

	policyObj := bundleMap.Policies[bundleMrn]
	frameworkObj := bundleMap.Frameworks[bundleMrn]

	disabledQuery := &Mquery{
		Mql: `// Disabled
		if(false) { return false }`,
		CodeId: "",
	}
	cb, err := disabledQuery.Compile(nil, compilerConf)
	if err != nil {
		return nil, err
	}
	disabledQuery.CodeId = cb.GetCodeV2().GetId()

	builder := &resolvedPolicyBuilder{
		bundleMrn:            bundleMrn,
		bundleMap:            bundleMap,
		assetFilters:         assetFilterMap,
		policyFiltersV2:      mql.GetFeatures(ctx).IsActive(mql.PolicyFiltersV2),
		nodes:                map[string]rpBuilderNode{},
		reportsToEdges:       map[string][]string{},
		reportsFromEdges:     map[string][]edgeImpact{},
		policyScoringSystems: map[string]ScoringSystem{},
		actionOverrides:      map[string]Action{},
		impactOverrides:      map[string]*Impact{},
		riskMagnitudes:       map[string]*RiskMagnitude{},
		propsCache:           NewPropsCache(),
		queryTypes:           map[string]queryType{},
		now:                  now,
		disabledQuery:        disabledQuery,
		riskDataQueryInfos:   map[string][]riskDataQueryRef{},
		foldedOverrideMql:    map[string]string{},
		addedPolicies:        map[string]bool{},
	}

	builder.gatherGlobalInfoFromPolicies(policyObj)
	builder.gatherGlobalInfoFromFramework(frameworkObj)
	builder.collectQueryTypes(bundleMrn, builder.queryTypes, map[string]struct{}{})

	builder.addPolicy(policyObj)

	if frameworkObj != nil {
		builder.addFramework(frameworkObj)
	}

	resolvedPolicyExecutionChecksum := BundleExecutionChecksum(ctx, policyObj, frameworkObj)
	assetFiltersChecksum, err := ChecksumAssetFilters(assetFilters, compilerConf)
	if err != nil {
		return nil, err
	}

	builderData := &rpBuilderData{
		baseChecksum: checksumStrings(resolvedPolicyExecutionChecksum, assetFiltersChecksum, "v2"),
		propsCache:   builder.propsCache,
		compilerConf: compilerConf,
	}

	resolvedPolicy := &ResolvedPolicy{
		ExecutionJob: &ExecutionJob{
			Checksum: "",
			Queries:  map[string]*ExecutionQuery{},
		},
		CollectorJob: &CollectorJob{
			Checksum:         "",
			ReportingJobs:    map[string]*ReportingJob{},
			ReportingQueries: map[string]*StringArray{},
			Datapoints:       map[string]*DataQueryInfo{},
			RiskMrns:         map[string]*StringArray{},
			RiskFactors:      map[string]*RiskFactor{},
			RiskDataQueries:  map[string]*RiskDataInfo{},
		},
		Filters:                assetFilters,
		GraphExecutionChecksum: resolvedPolicyExecutionChecksum,
		FiltersChecksum:        assetFiltersChecksum,
	}

	// We will walk the graph from the non prunable nodes out. This means that if something is not connected
	// to a non prunable node, it will not be included in the resolved policy
	nonPrunables := make([]rpBuilderNode, 0, len(builder.nodes))

	for _, n := range builder.nodes {
		if !n.isPrunable() {
			nonPrunables = append(nonPrunables, n)
		}
	}

	visited := make(map[string]struct{}, len(builder.nodes))
	var walk func(node rpBuilderNode) error
	walk = func(node rpBuilderNode) error {
		// Check if we've already visited this node
		if _, ok := visited[node.getId()]; ok {
			return nil
		}
		visited[node.getId()] = struct{}{}

		// Build the necessary parts of the resolved policy for each node
		if err := node.build(resolvedPolicy, builderData); err != nil {
			log.Error().Err(err).Str("node", node.getId()).Msg("error building node")
			return err
		}
		// Walk to each parent node and recurse
		for _, edge := range builder.reportsToEdges[node.getId()] {
			if edgeNode, ok := builder.nodes[edge]; ok {
				if err := walk(edgeNode); err != nil {
					return err
				}
			} else {
				log.Debug().Str("from", node.getId()).Str("to", edge).Msg("edge not found")
			}
		}
		return nil
	}

	for _, n := range nonPrunables {
		if err := walk(n); err != nil {
			return nil, err
		}
	}

	// Populate RiskDataQueries after all nodes are built, since execution query
	// nodes may be built after their sibling risk factor node during graph walk.
	for riskMrn, queryRefs := range builder.riskDataQueryInfos {
		info := &RiskDataInfo{DatapointChecksums: map[string]string{}}
		for _, ref := range queryRefs {
			eq, ok := resolvedPolicy.ExecutionJob.Queries[ref.codeId]
			if !ok {
				continue
			}
			// Pick the entrypoint datapoint — the primary result of the query
			entrypoints := eq.Code.CodeV2.Entrypoints()
			if len(entrypoints) == 0 {
				continue
			}
			checksum := eq.Code.CodeV2.Checksums[entrypoints[0]]
			info.DatapointChecksums[ref.queryMrn] = checksum
		}
		if len(info.DatapointChecksums) > 0 {
			resolvedPolicy.CollectorJob.RiskDataQueries[riskMrn] = info
		}
	}

	// We need to connect the reporting jobs. We've stored them by uuid in the collector job. However,
	// our graph uses the qr id to connect them.
	reportingJobsByQrId := make(map[string]*ReportingJob, len(resolvedPolicy.CollectorJob.ReportingJobs))
	for _, rj := range resolvedPolicy.CollectorJob.ReportingJobs {
		if _, ok := reportingJobsByQrId[rj.QrId]; ok {
			// We should never have multiple reporting jobs with the same qr id. Scores are stored
			// by qr id, not by uuid. This would cause issues where scores would flop around
			log.Error().Str("qr_id", rj.QrId).Msg("multiple reporting jobs with the same qr id")
			return nil, errors.New("multiple reporting jobs with the same qr id")
		}
		reportingJobsByQrId[rj.QrId] = rj
	}

	// For each parent qr id, we need to connect the child reporting jobs with the impact.
	// connectReportingJobNotifies will add the link from the child to the parent, and
	// the parent to the child with the impact
	for parentQrId, edges := range builder.reportsFromEdges {
		for _, edge := range edges {
			parent := reportingJobsByQrId[parentQrId]
			if parent == nil {
				// It's possible that the parent reporting job was not included in the resolved policy
				// because it was not connected to a leaf node (e.g. a policy that was not connected to
				// any check or data query). In this case, we can just skip it
				log.Debug().Str("parent", parentQrId).Msg("reporting job not found")
				continue
			}

			if child, ok := reportingJobsByQrId[edge.edge]; ok {
				// Also possible a child was not included in the resolved policy
				connectReportingJobNotifies(child, parent, edge.impact)
			}
		}
	}

	rootReportingJob := reportingJobsByQrId[bundleMrn]
	if rootReportingJob == nil {
		return nil, NewAssetMatchError(bundleMrn, "policies", "no-matching-policy", assetFilters, policyObj.ComputedFilters)
	}
	rootReportingJob.QrId = "root"

	resolvedPolicy.ReportingJobUuid = rootReportingJob.Uuid

	refreshChecksums(resolvedPolicy.ExecutionJob, resolvedPolicy.CollectorJob)
	for _, rj := range resolvedPolicy.CollectorJob.ReportingJobs {
		rj.RefreshChecksum()
	}

	return resolvedPolicy, nil
}

// resolvedPolicyBuilder contains data that helps build the resolved policy. It maintains a graph of nodes.
// These nodes are the policies, controls, frameworks, checks, data queries, and execution queries. They
// get a chance to add themselves to the resolved policy in the way that they need to be added. They all
// add reporting jobs. Some nodes do other things like add the compiled query to the resolved policy. These nodes
// are connected by edges. These edges are the edges used to connect the reporting jobs in the resolved policy.
// Edges are added using the addEdge method. This will take care of maintaining the notifies edge and the childJobs
// edge from the reporting jobs simultaneously so that they are in sync.
type resolvedPolicyBuilder struct {
	// bundleMrn is the mrn of the bundle that is being resolved. It will be replaced by "root" in the
	// resolved policy's reporting jobs so that it can be reused by other bundles that are identical in
	// everything except the mrn of the root.
	bundleMrn string
	// bundleMap is the bundle that is being resolved converted into a PolicyBundleMap
	bundleMap *PolicyBundleMap

	// nodes is a map of all the nodes that are in the graph. These nodes will build the resolved
	// policy. nodes is walked from the non prunable nodes out. This means that if something is not
	// connected to a non prunable node, it will not be included in the resolved policy
	nodes map[string]rpBuilderNode
	// reportsToEdges maintains the notifies edges from the reporting jobs.
	reportsToEdges map[string][]string
	// reportsFromEdges maintains the childJobs edges from the reporting jobs. This is where the impact
	// is stored.
	reportsFromEdges map[string][]edgeImpact

	// assetFilters is the asset filters that are used to select the policies and queries that are
	// run
	assetFilters map[string]struct{}
	// policyFiltersV2 chooses the V2 filter rules: addPolicy looks at every
	// policy and keeps the ones in which something applies (filter_rules.go)
	policyFiltersV2 bool
	// policyScoringSystems is a map of the scoring systems for each policy
	policyScoringSystems map[string]ScoringSystem
	// actionOverrides is a map of the actions that are overridden by the policies
	actionOverrides map[string]Action
	// impactOverrides is a map of the impacts that are overridden by the policies. The worst impact
	// is used
	impactOverrides map[string]*Impact
	// riskMagnitudes is a map of the risk magnitudes that are set for risk factors
	riskMagnitudes map[string]*RiskMagnitude
	// queryTypes is a map of the query types for each query. A query can be a scoring query, a data query,
	// or both. We analyze all matching policies to determine the query type. If a query shows up in checks,
	// it is a scoring query. If it shows up in data queries, it is a data query. If it shows up in both, it is
	// set to both.
	queryTypes map[string]queryType
	// propsCache is a cache of the properties that are used in the queries
	propsCache PropsCache
	// now is the time that the resolved policy is being built
	now time.Time
	// disabledQuery represents a query that is disabled. We need to inject this for disabled queries
	// because we want to report a score of U for them. We cannot just insert a reporting job without
	// a query because there is a bug in the clients that expects those reporting jobs to be connected
	// to a query that runs
	disabledQuery *Mquery
	// riskDataQueryInfos maps risk factor MRN → list of data query refs.
	// Populated during addRiskFactor, consumed after graph walk to build RiskDataQueries.
	riskDataQueryInfos map[string][]riskDataQueryRef
	// foldedOverrideMql records the replacement MQL each override folded onto a
	// check, keyed by check MRN. Only used to spot two overlays replacing the
	// same check's implementation, which is last-writer-wins and otherwise
	// silent. See the fold in gatherGlobalInfoFromGroup.
	foldedOverrideMql map[string]string
	// addedPolicies has the result of addPolicy for each policy, by MRN
	addedPolicies map[string]bool
}

type riskDataQueryRef struct {
	codeId   string
	queryMrn string
}

type edgeImpact struct {
	edge   string
	impact *Impact
}

// rpBuilderNode is a node in the graph. It represents a policy, control, framework, check, data query, or execution query.
// Each node implementation decides how it needs to be added to the resolved policy. It is currently assumed that
// each node will add a reporting job to the resolved policy, as the edges are used to automatically connect the reporting jobs.
type rpBuilderNode interface {
	// getId returns the id of the node. This is used to identify the node in the graph, a mrn or code id
	getId() string
	// isPrunable returns whether the node can be pruned from the graph. It will be pruned if a non-prunable node
	// doesn't have a path TO it. In context of building the resolved policy, this means that the node is not connected
	// to an executable query, or is the root node.
	isPrunable() bool
	// build is responsible for updating the resolved policy. It will add things like reporting jobs, connect datapoints,
	// adding the compiled query, etc.
	build(*ResolvedPolicy, *rpBuilderData) error
}

// rpBuilderData is the data that is used to build the resolved policy
type rpBuilderData struct {
	baseChecksum string
	propsCache   PropsCache
	compilerConf mqlc.CompilerConfig
}

func (d *rpBuilderData) relativeChecksum(s string) string {
	return checksumStrings(d.baseChecksum, s)
}

// rpBuilderPolicyNode is a node that represents a policy in the graph. It will add a reporting job to the resolved policy
// for the policy
type rpBuilderPolicyNode struct {
	policy        *Policy
	scoringSystem ScoringSystem
	isRoot        bool
}

func (n *rpBuilderPolicyNode) getId() string {
	return n.policy.Mrn
}

func (n *rpBuilderPolicyNode) isPrunable() bool {
	// We do not allow pruning the root node. This covers cases where the policy matches the asset filters,
	// but we have no active checks or queries. This will end up reporting a U for the score

	// The space policy is not prunable because its score is the one that is actually used to determine an
	// asset score. This is because the asset score is dropped and recomputed to become a combination of
	// the security and vulnerability scores
	isSpace := strings.HasPrefix(n.policy.Mrn, "//captain.api.mondoo.app/spaces/")
	return !n.isRoot && !isSpace
}

func (n *rpBuilderPolicyNode) build(rp *ResolvedPolicy, data *rpBuilderData) error {
	if n.isRoot {
		// If the policy is the root, we need a different checksum for the reporting job because we want it
		// to be reusable by other bundles that are identical in everything except the root mrn
		addReportingJob(n.policy.Mrn, true, data.relativeChecksum(n.policy.GraphExecutionChecksum), ReportingJob_POLICY, rp, false)
	} else {
		// the uuid used to be a checksum of the policy mrn, impact, and action
		// I don't think this can be correct in all cases as you could at some point
		// have a policy report to multiple other policies with different impacts
		// (we don't have that case right now)
		// These checksum changes should be accounted for in the root
		rj := addReportingJob(n.policy.Mrn, true, data.relativeChecksum(n.policy.Mrn), ReportingJob_POLICY, rp, true)
		rj.ScoringSystem = n.scoringSystem
	}

	return nil
}

// rpBuilderGenericQueryNode is a node that represents a query by mrn in the graph. It will add a reporting job,
// and fill out the reporting queries in the resolved policy
type rpBuilderGenericQueryNode struct {
	// queryMrn is the mrn of the query
	queryMrn string
	// queryType is the type of query. It can be a scoring query, a data query, or both
	queryType queryType
	// selectedCodeId is the code id that actually gets executed. It is the code id of the specific query
	// that is run, traversed down the variants if necessary. We keep track of this because we need to connect
	// controls to the specific query that is run so they are not influenced by impacts
	selectedCodeId string
}

func (n *rpBuilderGenericQueryNode) getId() string {
	return n.queryMrn
}

func (n *rpBuilderGenericQueryNode) isPrunable() bool {
	return true
}

func (n *rpBuilderGenericQueryNode) build(rp *ResolvedPolicy, data *rpBuilderData) error {
	reportingJobUUID := data.relativeChecksum(n.queryMrn)

	rjType := ReportingJob_UNSPECIFIED
	switch n.queryType {
	case queryTypeScoring:
		rjType = ReportingJob_CHECK
	case queryTypeData:
		rjType = ReportingJob_DATA_QUERY
	case queryTypeBoth:
		rjType = ReportingJob_CHECK_AND_DATA_QUERY
	}
	addReportingJob(n.queryMrn, true, reportingJobUUID, rjType, rp, true)

	// Add scoring queries to the reporting queries section
	if n.queryType == queryTypeScoring || n.queryType == queryTypeBoth {
		codeIdReportingJobUUID := data.relativeChecksum(n.selectedCodeId)

		if _, ok := rp.CollectorJob.ReportingQueries[n.selectedCodeId]; !ok {
			rp.CollectorJob.ReportingQueries[n.selectedCodeId] = &StringArray{}
		}

		// Add the reporting job to the reporting queries if it does not already exist
		if !slices.Contains(rp.CollectorJob.ReportingQueries[n.selectedCodeId].Items, codeIdReportingJobUUID) {
			rp.CollectorJob.ReportingQueries[n.selectedCodeId].Items = append(rp.CollectorJob.ReportingQueries[n.selectedCodeId].Items, codeIdReportingJobUUID)
		}
	}

	return nil
}

// rpBuilderExecutionQueryNode is a node that represents a executable query in the graph. It will add a reporting job to the resolved policy,
// and add the compiled query to the execution job, and connect the datapoints to the reporting job.
// This node is a leaf. Anything connected to an executable query will not be pruned.
// This node is represented by a code id in the reporting jobs. We do not apply impact at this point so
// any scores will be either 0 or 100
type rpBuilderExecutionQueryNode struct {
	query *Mquery
}

func (n *rpBuilderExecutionQueryNode) getId() string {
	return n.query.CodeId
}

func (n *rpBuilderExecutionQueryNode) isPrunable() bool {
	// Executable queries are leaf nodes in the graph. They cannot be pruned
	// If something is connected to an executable query, we want to keep it around
	return false
}

func (n *rpBuilderExecutionQueryNode) build(rp *ResolvedPolicy, data *rpBuilderData) error {
	executionQuery, err := n.compile(rp, data)
	if err != nil {
		// One query that does not compile must not fail the whole policy. It is
		// reported as an error instead, and everything else still runs.
		log.Warn().Err(err).
			Str("mrn", n.query.Mrn).
			Str("code_id", n.query.CodeId).
			Msg("query failed to compile, it will be reported as an error")
		executionQuery, err = uncompilableExecutionQuery(n.query, err, rp.CollectorJob, data.compilerConf)
		if err != nil {
			return err
		}
	}
	// Add the query to the execution job
	rp.ExecutionJob.Queries[n.query.CodeId] = executionQuery

	codeIdReportingJobUUID := data.relativeChecksum(n.query.CodeId)

	// Create a reporting job for the code id
	codeIdReportingJob := addReportingJob(n.query.CodeId, false, codeIdReportingJobUUID, ReportingJob_EXECUTION_QUERY, rp, false)
	// Connect the datapoints to the reporting job
	err = connectDatapointsToReportingJob(executionQuery, codeIdReportingJob, rp.CollectorJob.Datapoints)
	if err != nil {
		return err
	}

	return nil
}

// compile compiles the properties and the query. The compiled properties are
// added to the execution job and the datapoints of the query are collected into
// the collector job
func (n *rpBuilderExecutionQueryNode) compile(rp *ResolvedPolicy, data *rpBuilderData) (*ExecutionQuery, error) {
	propTypes, propToChecksums, err := compileProps(n.query, rp, data)
	if err != nil {
		return nil, err
	}
	executionQuery, _, err := mquery2executionQuery(n.query, propTypes, propToChecksums, rp.CollectorJob, false, data.compilerConf)
	if err != nil {
		return nil, err
	}
	return executionQuery, nil
}

// uncompilableExecutionQuery builds the execution query for a query that failed
// to compile. Clients that know CompileError don't run it and report the error
// for each of its datapoints. Older clients run the stand-in code, which returns
// nothing, so the query ends up skipped instead of being waited on forever.
//
// The stand-in keeps the code id of the original query, because the reporting
// jobs and reporting queries refer to the query by it. Its code embeds that code
// id, so that its datapoints are not shared with any other query.
func uncompilableExecutionQuery(query *Mquery, compileErr error, collectorJob *CollectorJob, conf mqlc.CompilerConfig) (*ExecutionQuery, error) {
	standIn := &Mquery{
		Mql: "if(false) { return " + strconv.Quote(query.CodeId) + " }",
	}
	executionQuery, _, err := mquery2executionQuery(standIn, nil, nil, collectorJob, false, conf)
	if err != nil {
		return nil, err
	}
	executionQuery.Code.CodeV2.Id = query.CodeId
	executionQuery.Query = query.Mql
	executionQuery.Checksum = checksumStrings(query.Checksum, "uncompilable")
	executionQuery.CompileError = compileErr.Error()
	return executionQuery, nil
}

// rpBuilderFrameworkNode is a node that represents a framework in the graph. It will add a reporting job to the resolved policy
type rpBuilderFrameworkNode struct {
	frameworkMrn string
}

func (n *rpBuilderFrameworkNode) getId() string {
	return n.frameworkMrn
}

func (n *rpBuilderFrameworkNode) isPrunable() bool {
	return true
}

func (n *rpBuilderFrameworkNode) build(rp *ResolvedPolicy, data *rpBuilderData) error {
	addReportingJob(n.frameworkMrn, true, data.relativeChecksum(n.frameworkMrn), ReportingJob_FRAMEWORK, rp, true)
	return nil
}

// rpBuilderControlNode is a node that represents a control in the graph. It will add a reporting job to the resolved policy
type rpBuilderControlNode struct {
	controlMrn string
}

func (n *rpBuilderControlNode) getId() string {
	return n.controlMrn
}

func (n *rpBuilderControlNode) isPrunable() bool {
	return true
}

func (n *rpBuilderControlNode) build(rp *ResolvedPolicy, data *rpBuilderData) error {
	addReportingJob(n.controlMrn, true, data.relativeChecksum(n.controlMrn), ReportingJob_CONTROL, rp, true)
	return nil
}

// rpBuilderRiskFactorNode is a node that represents a risk factor in the graph. It will add a reporting job to the resolved policy,
// and fill out the RiskFactors and RiskMrns sections in the collector job
type rpBuilderRiskFactorNode struct {
	riskFactor      *RiskFactor
	magnitude       *RiskMagnitude
	selectedCodeIds []string
}

func (n *rpBuilderRiskFactorNode) getId() string {
	return n.riskFactor.Mrn
}

func (n *rpBuilderRiskFactorNode) isPrunable() bool {
	return true
}

func (n *rpBuilderRiskFactorNode) build(rp *ResolvedPolicy, data *rpBuilderData) error {
	risk := n.riskFactor
	if n.magnitude != nil {
		risk.Magnitude = n.magnitude
	}
	rp.CollectorJob.RiskFactors[risk.Mrn] = &RiskFactor{
		Scope:                   risk.Scope,
		Magnitude:               risk.Magnitude,
		Resources:               risk.Resources,
		DeprecatedV11Magnitude:  risk.Magnitude.GetValue(),
		DeprecatedV11IsAbsolute: risk.Magnitude.GetIsToxic(),
	}
	reportingJobUUID := data.relativeChecksum(risk.Mrn)
	addReportingJob(risk.Mrn, true, reportingJobUUID, ReportingJob_RISK_FACTOR, rp, true)

	for _, codeId := range n.selectedCodeIds {
		uuid := data.relativeChecksum(codeId)
		if _, ok := rp.CollectorJob.RiskMrns[uuid]; !ok {
			rp.CollectorJob.RiskMrns[uuid] = &StringArray{
				Items: []string{},
			}
		}
		rp.CollectorJob.RiskMrns[uuid].Items = append(rp.CollectorJob.RiskMrns[uuid].Items, risk.Mrn)
	}

	return nil
}

func (b *resolvedPolicyBuilder) addEdge(from, to string, impact *Impact) {
	if _, ok := b.reportsToEdges[from]; !ok {
		b.reportsToEdges[from] = make([]string, 0, 1)
	}
	if slices.Contains(b.reportsToEdges[from], to) {
		return
	}
	b.reportsToEdges[from] = append(b.reportsToEdges[from], to)

	if _, ok := b.reportsFromEdges[to]; !ok {
		b.reportsFromEdges[to] = make([]edgeImpact, 0, 1)
	}

	b.reportsFromEdges[to] = append(b.reportsFromEdges[to], edgeImpact{edge: from, impact: impact})
}

func (b *resolvedPolicyBuilder) addNode(node rpBuilderNode) {
	b.nodes[node.getId()] = node
}

type queryType int

const (
	queryTypeScoring queryType = iota
	queryTypeData
	queryTypeBoth
)

// collectQueryTypes collects the query types for each query in the policy. A query can be a scoring query, a data query,
// or both. We analyze all matching policies to determine the query type. If a query shows up in checks, it is a scoring query.
// If it shows up in data queries, it is a data query. If it shows up in both, it is set to both.
// visited has the MRNs of the policies that are done.
func (b *resolvedPolicyBuilder) collectQueryTypes(policyMrn string, acc map[string]queryType, visited map[string]struct{}) {
	policy := b.bundleMap.Policies[policyMrn]
	if policy == nil {
		return
	}
	if _, ok := visited[policyMrn]; ok {
		return
	}
	visited[policyMrn] = struct{}{}

	var accumulate func(queryMrn string, t queryType)
	accumulate = func(queryMrn string, t queryType) {
		if existing, ok := acc[queryMrn]; !ok {
			// If it doesn't exist, add it
			acc[queryMrn] = t
		} else {
			if existing != t && existing != queryTypeBoth {
				// If it exists, but is different, set it to both
				acc[queryMrn] = queryTypeBoth
			}
		}
		q := b.bundleMap.Queries[queryMrn]
		if q == nil {
			return
		}

		for _, v := range q.Variants {
			accumulate(v.Mrn, t)
		}
	}

	for _, g := range policy.Groups {
		if !b.isGroupMatching(g) {
			// skip groups that don't match
			continue
		}

		for _, c := range g.Checks {
			accumulate(c.Mrn, queryTypeScoring)
		}

		for _, q := range g.Queries {
			accumulate(q.Mrn, queryTypeData)
		}

		for _, pRef := range g.Policies {
			// recursively collect query types from referenced policies
			b.collectQueryTypes(pRef.Mrn, acc, visited)
		}
	}

	// queries in risk factors are checks
	for _, r := range policy.RiskFactors {
		for _, c := range r.Checks {
			accumulate(c.Mrn, queryTypeScoring)
		}
		for _, q := range r.Queries {
			accumulate(q.Mrn, queryTypeData)
		}
	}
}

func (b *resolvedPolicyBuilder) gatherGlobalInfoFromFramework(framework *Framework) {
	actions := b.actionOverrides

	if framework == nil {
		return
	}

	for _, fRef := range framework.Dependencies {
		f := b.bundleMap.Frameworks[fRef.Mrn]
		if f == nil {
			continue
		}
		b.gatherGlobalInfoFromFramework(f)
	}

	for _, g := range framework.Groups {
		if !b.isGroupMatching(g) {
			continue
		}

		for _, c := range g.Controls {
			action := normalizeAction(g.Type, c.Action, nil)
			if action != Action_UNSPECIFIED && action != Action_MODIFY {
				actions[c.Mrn] = action
			}
		}
	}
}

// gatherGlobalInfoFromPolicies gathers the overrides of the policy and of all the policies that it uses. The entry
// that comes last wins, and a policy comes after the policies that it uses. A policy that is used in several places
// counts once, at the last place, which gives the same result as gathering it at each of them.
func (b *resolvedPolicyBuilder) gatherGlobalInfoFromPolicies(policy *Policy) {
	// Going backwards, the last place of a policy is the first that is found.
	steps := []func(){}
	seen := map[*Policy]struct{}{}
	var visit func(policy *Policy)
	visit = func(policy *Policy) {
		if _, ok := seen[policy]; ok {
			return
		}
		seen[policy] = struct{}{}

		steps = append(steps, func() { b.gatherGlobalInfoFromRiskFactors(policy) })
		for _, g := range slices.Backward(policy.Groups) {
			if !b.isGroupMatching(g) {
				continue
			}
			steps = append(steps, func() { b.gatherGlobalInfoFromGroup(policy, g) })
			for _, pRef := range slices.Backward(g.Policies) {
				steps = append(steps, func() { b.gatherGlobalInfoFromPolicyRef(g, pRef) })
				visit(b.bundleMap.Policies[pRef.Mrn])
			}
		}
	}
	visit(policy)

	for _, step := range slices.Backward(steps) {
		step()
	}
}

func (b *resolvedPolicyBuilder) gatherGlobalInfoFromPolicyRef(g *PolicyGroup, pRef *PolicyRef) {
	action := normalizeAction(g.Type, pRef.Action, pRef.Impact)
	if action != Action_UNSPECIFIED && action != Action_MODIFY {
		b.actionOverrides[pRef.Mrn] = action
	}

	if pRef.Impact != nil {
		b.impactOverrides[pRef.Mrn] = pRef.Impact
	}

	if pRef.ScoringSystem != ScoringSystem_SCORING_UNSPECIFIED {
		b.policyScoringSystems[pRef.Mrn] = pRef.ScoringSystem
	} else if p, ok := b.bundleMap.Policies[pRef.Mrn]; ok {
		b.policyScoringSystems[pRef.Mrn] = p.ScoringSystem
	}
}

// gatherGlobalInfoFromGroup gathers the overrides of the checks and queries of the group. We apply this information in
// a second pass when building the nodes
func (b *resolvedPolicyBuilder) gatherGlobalInfoFromGroup(policy *Policy, g *PolicyGroup) {
	actions := b.actionOverrides
	impacts := b.impactOverrides

	// We always want to select the worst impact that we find
	getWorstImpact := func(impact1 *Impact, impact2 *Impact) *Impact {
		if impact1 == nil {
			return impact2
		}
		if impact2 == nil {
			return impact1
		}

		if impact1.Value.GetValue() > impact2.Value.GetValue() {
			return impact1
		}
		return impact2
	}

	for _, c := range g.Checks {
		// Fold an override's own content onto the check it references.
		// Mquery.Merge is already overlay-on-base - set fields win, unset
		// ones fall back - and gatherLocalAssetFilters and UpdateChecksums
		// both apply it to group checks already. addPolicy is the one place
		// that used to throw the group entry away and run the referenced
		// check verbatim, which is why an override supplying replacement
		// MQL had no effect (mondoohq/server#20175).
		//
		// Folding here rather than in addPolicy keeps it ahead of
		// collectQueryTypes and addQuery, which both read bundleMap.
		//
		// The merged result goes back into bundleMap, which is shared by
		// the whole resolution tree, so several overlays overriding the
		// same check compound in policy-visit order: the second one folds
		// onto the first one's result, not onto the original base. For
		// impact that is a no-op, since AddBase only fills unset fields;
		// for replacement MQL the later overlay inherits the earlier
		// replacement rather than the base implementation. Isolating them
		// would mean giving each policy its own view of the query map.
		if base, ok := b.bundleMap.Queries[c.Mrn]; ok && base != nil && isOverride(c.Action, g.Type) {
			merged := c.Merge(base)
			if c.Mql != "" {
				// The override states an implementation, so the base's
				// variants must not be inherited: addQuery prefers variants
				// over MQL and would pick a variant's code id instead of
				// the replacement the author wrote.
				merged.Variants = nil

				// Two overlays replacing the same implementation is
				// last-writer-wins, and the loser leaves no trace in the
				// report. Say so, since the only other symptom is a check
				// running MQL its author did not write.
				if prev, ok := b.foldedOverrideMql[c.Mrn]; ok && prev != c.Mql {
					log.Warn().
						Str("mrn", c.Mrn).
						Str("policy", policy.Mrn).
						Msg("multiple overrides replace the same check's mql, only the last one applies")
				}
				b.foldedOverrideMql[c.Mrn] = c.Mql
			}
			b.bundleMap.Queries[c.Mrn] = merged
		}

		impact := c.Impact
		if qBundle, ok := b.bundleMap.Queries[c.Mrn]; ok {
			// Check the impact defined on the query
			impact = getWorstImpact(impact, qBundle.Impact)
		}

		impact = getWorstImpact(impact, impacts[c.Mrn])

		action := normalizeAction(g.Type, c.Action, impact)
		if action != Action_UNSPECIFIED && action != Action_MODIFY {
			actions[c.Mrn] = action

			// If the action is ignore, then the check is snoozed
			if action == Action_IGNORE {
				if impact == nil {
					impact = &Impact{}
				}
				impact.Scoring = ScoringSystem_IGNORE_SCORE
				impact.Action = Action_IGNORE
			}
		}

		if impact != nil {
			impacts[c.Mrn] = impact
		}
	}

	for _, q := range g.Queries {
		if q.Action != Action_UNSPECIFIED {
			action := normalizeAction(g.Type, q.Action, q.Impact)
			if action != Action_UNSPECIFIED && action != Action_MODIFY {
				actions[q.Mrn] = action
			}
		}
	}
}

// gatherGlobalInfoFromRiskFactors gathers the magnitudes and actions of the risk factors of the policy
func (b *resolvedPolicyBuilder) gatherGlobalInfoFromRiskFactors(policy *Policy) {
	for _, r := range policy.RiskFactors {
		if r.Magnitude != nil {
			b.riskMagnitudes[r.Mrn] = r.Magnitude
		}

		if r.Action != Action_UNSPECIFIED && r.Action != Action_MODIFY {
			b.actionOverrides[r.Mrn] = r.Action
		}
	}
}

func canRun(action Action) bool {
	return action != Action_DEACTIVATE && action != Action_OUT_OF_SCOPE
}

type group interface {
	GetReviewStatus() ReviewStatus
	GetStartDate() int64
	GetEndDate() int64
}

type groupWithFilters interface {
	group
	GetFilters() *Filters
}

type groupWithValidity interface {
	group
	GetValid() *Validity
}

// isGroupMatching checks if the policy group is matching. A policy group is matching if it is not rejected,
// it has started, and it is not expired. If it has filters, it must have at least one filter that matches the asset filters
func (b *resolvedPolicyBuilder) isGroupMatching(group group) bool {
	if group.GetReviewStatus() == ReviewStatus_REJECTED {
		return false
	}

	if groupWithValidity, ok := group.(groupWithValidity); ok && groupWithValidity.GetValid() != nil {
		valid := groupWithValidity.GetValid()
		if valid.From != nil && time.Unix(valid.From.GetSeconds(), 0).After(b.now) {
			return false
		}
		if valid.Until != nil {
			validTime := time.Unix(valid.Until.GetSeconds(), 0)
			if validTime.Before(b.now) {
				return false
			}
		}
	}

	if group.GetStartDate() != 0 && time.Unix(group.GetStartDate(), 0).After(b.now) {
		return false
	}

	if group.GetEndDate() != 0 {
		endDate := time.Unix(group.GetEndDate(), 0)
		if endDate.Before(b.now) {
			return false
		}
	}

	if groupWithFilters, ok := group.(groupWithFilters); ok {
		if groupWithFilters.GetFilters() == nil || len(groupWithFilters.GetFilters().Items) == 0 {
			return true
		}

		for _, filter := range groupWithFilters.GetFilters().Items {
			if _, ok := b.assetFilters[filter.CodeId]; ok {
				return true
			}
		}
	} else {
		return true
	}

	return false
}

// addPolicy recurses a policy and adds all the nodes and edges to the graph. It will add the policy, its dependent policies, checks, and queries.
// A policy that is used in several places is added once.
func (b *resolvedPolicyBuilder) addPolicy(policy *Policy) bool {
	added, ok := b.addedPolicies[policy.Mrn]
	if !ok {
		added = b.addPolicyOnce(policy)
		b.addedPolicies[policy.Mrn] = added
	}
	return added
}

func (b *resolvedPolicyBuilder) addPolicyOnce(policy *Policy) bool {
	action := b.actionOverrides[policy.Mrn]

	// Check if we can run this policy. If not, then we do not add it to the graph
	if !canRun(action) {
		return false
	}

	if !b.policyFiltersV2 && !b.anyFilterMatches(policy.ComputedFilters) {
		return false
	}
	propsBefore := b.propsBeforePolicy()

	b.propsCache.Add(policy.Props...)

	// Add node for policy
	scoringSystem := b.policyScoringSystems[policy.Mrn]
	b.addNode(&rpBuilderPolicyNode{policy: policy, scoringSystem: scoringSystem, isRoot: b.bundleMrn == policy.Mrn})
	hasMatchingGroup := false
	for _, g := range policy.Groups {
		if !b.isGroupMatching(g) {
			continue
		}
		hasMatchingGroup = true
		for _, pRef := range g.Policies {
			p := b.bundleMap.Policies[pRef.Mrn]
			if b.addPolicy(p) {
				var impact *Impact
				if pRefAction, ok := b.actionOverrides[pRef.Mrn]; ok && pRefAction == Action_IGNORE {
					impact = &Impact{
						Scoring: ScoringSystem_IGNORE_SCORE,
						Action:  Action_IGNORE,
					}
				} else if i, ok := b.impactOverrides[pRef.Mrn]; ok {
					impact = i
				}
				b.addEdge(pRef.Mrn, policy.Mrn, impact)
			}
		}

		for _, c := range g.Checks {
			// Check the action. If it's an override, we don't need to add the check
			// because it will get included in a policy that wants it run.
			// This will prevent the check from being connected to the policy that
			// overrides its action
			if isOverride(c.Action, g.Type) {
				b.propsCache.Add(c.Props...)
				continue
			}

			c, ok := b.bundleMap.Queries[c.Mrn]
			if !ok {
				log.Warn().Str("mrn", c.Mrn).Msg("check not found in bundle")
				continue
			}

			if _, ok := b.addQuery(c); ok {
				action := b.actionOverrides[c.Mrn]
				var impact *Impact
				if action == Action_IGNORE {
					impact = &Impact{
						Scoring: ScoringSystem_IGNORE_SCORE,
						Action:  Action_IGNORE,
					}
				} else if i := b.impactOverrides[c.Mrn]; i.GetValue() != nil {
					// The check's severity has to reach the policy's score
					// calculator: banded scoring buckets a check into its
					// critical/high/medium/low band from the impact on this
					// edge, and decayed scoring scales its weight by it.
					// Without it every check is treated as critical.
					//
					// Only the value is carried. Scoring and weight stay on
					// the variant/codeId -> check edge, which is where they
					// are applied; re-applying them here would double up. The
					// value itself is safe to repeat: it acts as a score floor
					// (100-impact) that the check score already satisfies.
					impact = &Impact{Value: &ImpactValue{Value: i.Value.Value}}
				}
				b.addEdge(c.Mrn, policy.Mrn, impact)
			}
		}

		for _, q := range g.Queries {
			// Check the action. If it's an override, we don't need to add the query
			// because it will get included in a policy that wants it run.
			// This will prevent the query from being connected to the policy that
			// overrides its action
			if isOverride(q.Action, g.Type) {
				b.propsCache.Add(q.Props...)
				continue
			}

			q, ok := b.bundleMap.Queries[q.Mrn]
			if !ok {
				log.Warn().Str("mrn", q.Mrn).Msg("query not found in bundle")
				continue
			}

			if _, ok := b.addQuery(q); ok {
				b.addEdge(q.Mrn, policy.Mrn, &Impact{
					Scoring: ScoringSystem_IGNORE_SCORE,
					Action:  Action_IGNORE,
				})
			}
		}
	}

	hasMatchingRiskFactor := false
	for _, r := range policy.RiskFactors {
		if len(r.Checks) == 0 {
			continue
		}

		added, err := b.addRiskFactor(r)
		if err != nil {
			log.Error().Err(err).Str("mrn", r.Mrn).Msg("error adding risk factor")
			continue
		}
		if added {
			b.addEdge(r.Mrn, policy.Mrn, &Impact{Scoring: ScoringSystem_IGNORE_SCORE, Action: Action_IGNORE})
			hasMatchingRiskFactor = true
		}
	}

	if b.policyFiltersV2 {
		return b.keepIfSomethingApplies(policy, propsBefore)
	}
	return hasMatchingGroup || hasMatchingRiskFactor
}

// addQuery adds a query to the graph. It will add the query, its variants, and connect the query to the variants
func (b *resolvedPolicyBuilder) addQuery(query *Mquery) (string, bool) {
	action := b.actionOverrides[query.Mrn]
	impact := b.impactOverrides[query.Mrn]
	queryType := b.queryTypes[query.Mrn]

	if !canRun(action) {
		if !b.anyFilterMatches(query.Filters) {
			return "", false
		}
		// Add node for execution query
		b.addNode(&rpBuilderExecutionQueryNode{query: b.disabledQuery})
		// Add node for query
		b.addNode(&rpBuilderGenericQueryNode{queryMrn: query.Mrn, selectedCodeId: b.disabledQuery.CodeId, queryType: queryType})
		// Add edge from execution query to query
		b.addEdge(b.disabledQuery.CodeId, query.Mrn, &Impact{Scoring: ScoringSystem_DISABLED})
		return b.disabledQuery.CodeId, true
	}

	if len(query.Variants) != 0 {
		// If we have variants, we need to find the first matching variant.
		// We will also recursively find the code id of the query that will
		// be run
		var matchingVariant *Mquery
		var selectedCodeId string
		for _, v := range query.Variants {
			q, ok := b.bundleMap.Queries[v.Mrn]
			if !ok {
				log.Warn().Str("mrn", v.Mrn).Msg("variant not found in bundle")
				continue
			}
			// A variant is not listed in any group, so gatherGlobalInfoFromGroup
			// never records an impact for it, and its own score would rate a
			// failing variant as critical whatever its check says. Carry the
			// check's impact value down, as on the check -> policy edge. Scoring
			// and weight stay on the variant -> check edge, where they are
			// already applied.
			if impact.GetValue() != nil && b.impactOverrides[q.Mrn].GetValue() == nil {
				b.impactOverrides[q.Mrn] = &Impact{Value: &ImpactValue{Value: impact.Value.Value}}
			}
			if codeId, added := b.addQuery(q); added {
				// The first matching variant is selected
				matchingVariant = q
				selectedCodeId = codeId
				break
			}
		}

		if matchingVariant == nil {
			return "", false
		}

		b.propsCache.Add(query.Props...)
		b.propsCache.Add(matchingVariant.Props...)

		// Add node for query
		b.addNode(&rpBuilderGenericQueryNode{queryMrn: query.Mrn, selectedCodeId: selectedCodeId, queryType: queryType})

		// Add edge from variant to query
		b.addEdge(matchingVariant.Mrn, query.Mrn, impact)

		return selectedCodeId, true
	} else {
		if !b.anyFilterMatches(query.Filters) {
			return "", false
		}

		b.propsCache.Add(query.Props...)

		// Add node for execution query
		b.addNode(&rpBuilderExecutionQueryNode{query: query})
		// Add node for query
		b.addNode(&rpBuilderGenericQueryNode{queryMrn: query.Mrn, selectedCodeId: query.CodeId, queryType: queryType})

		// Add edge from execution query to query
		b.addEdge(query.CodeId, query.Mrn, impact)

		return query.CodeId, true
	}
}

// addRiskFactor adds a risk factor to the graph. It will add the risk factor, its checks, and connect the checks to the risk factor
func (b *resolvedPolicyBuilder) addRiskFactor(riskFactor *RiskFactor) (bool, error) {
	action := b.actionOverrides[riskFactor.Mrn]
	if !canRun(action) {
		return false, nil
	}

	if !b.anyFilterMatches(riskFactor.Filters) {
		return false, nil
	}

	selectedCodeIds := make([]string, 0, len(riskFactor.Checks))
	for _, c := range riskFactor.Checks {
		if len(c.Variants) != 0 {
			return false, fmt.Errorf("risk factor checks cannot have variants")
		}
		if !b.anyFilterMatches(c.Filters) {
			continue
		}

		b.propsCache.Add(c.Props...)

		// Add node for execution query
		b.addNode(&rpBuilderExecutionQueryNode{query: c})
		// TODO: we should just score the risk factor normally, I don't know why we ignore the score
		b.addEdge(c.CodeId, riskFactor.Mrn, &Impact{Scoring: ScoringSystem_IGNORE_SCORE, Action: Action_IGNORE})

		selectedCodeIds = append(selectedCodeIds, c.CodeId)

		// TODO: we cannot use addQuery here because of the way cnspec tries to filter out
		// sending scores for queries that are risk factors. This code, which is in collector.go
		// needs to be refactored in such a way that it is natively integrated into the graph
		// the does the processing of the scores. The current implementation has a problem if
		// we have a child job on the risk factor that is mrn of the query.
		// if selectedCodeId, ok := b.addQuery(c); ok {
		// 	selectedCodeIds = append(selectedCodeIds, selectedCodeId)
		// 	b.addEdge(c.Mrn, riskFactor.Mrn, &Impact{Scoring: ScoringSystem_IGNORE_SCORE})
		// }
	}

	selectedDataQueryRefs := make([]riskDataQueryRef, 0, len(riskFactor.Queries))
	for _, q := range riskFactor.Queries {
		if len(q.Variants) != 0 {
			return false, fmt.Errorf("risk factor data queries cannot have variants")
		}
		if !b.anyFilterMatches(q.Filters) {
			continue
		}

		b.propsCache.Add(q.Props...)

		b.addNode(&rpBuilderExecutionQueryNode{query: q})

		selectedDataQueryRefs = append(selectedDataQueryRefs, riskDataQueryRef{codeId: q.CodeId, queryMrn: q.Mrn})
	}

	if len(selectedCodeIds) == 0 && len(selectedDataQueryRefs) == 0 {
		return false, nil
	}

	if len(selectedDataQueryRefs) > 0 {
		b.riskDataQueryInfos[riskFactor.Mrn] = selectedDataQueryRefs
	}

	b.addNode(&rpBuilderRiskFactorNode{
		riskFactor:      riskFactor,
		magnitude:       b.riskMagnitudes[riskFactor.Mrn],
		selectedCodeIds: selectedCodeIds,
	})

	return true, nil
}

func (b *resolvedPolicyBuilder) anyFilterMatches(f *Filters) bool {
	return f.Supports(b.assetFilters)
}

// addFramework adds a framework to the graph. It will add the framework, its dependent frameworks, its controls, and connect
// the controls to the framework
func (b *resolvedPolicyBuilder) addFramework(framework *Framework) bool {
	action := b.actionOverrides[framework.Mrn]
	if !canRun(action) {
		return false
	}

	// Create a node for the framework, but only if it's a valid framework mrn
	// Otherwise, we have the asset / space policies which we will connect
	// to. We need to do this because we cannot have a space framework and space
	// policy reporting job because they would have the same qr id.
	// If the node already exists, it's represented by the asset or space policy
	// and is not a valid framework mrn
	var impact *Impact
	if _, ok := b.nodes[framework.Mrn]; !ok {
		b.addNode(&rpBuilderFrameworkNode{frameworkMrn: framework.Mrn})
	} else {
		impact = &Impact{Scoring: ScoringSystem_IGNORE_SCORE, Action: Action_IGNORE}
	}

	for _, fmap := range framework.FrameworkMaps {
		for _, control := range fmap.Controls {
			if b.addControl(control) {
				b.addEdge(control.Mrn, fmap.FrameworkOwner.Mrn, b.actionToImpact(control.Mrn))
			}
		}
	}

	for _, fdep := range framework.Dependencies {
		f, ok := b.bundleMap.Frameworks[fdep.Mrn]
		if !ok {
			log.Warn().Str("mrn", fdep.Mrn).Msg("framework not found in bundle")
			continue
		}
		if b.addFramework(f) {
			b.addEdge(fdep.Mrn, framework.Mrn, impact)
		}
	}

	return true
}

// addControl adds a control to the graph and connect policies, controls, checks, and queries to the control
func (b *resolvedPolicyBuilder) addControl(control *ControlMap) bool {
	action := b.actionOverrides[control.Mrn]
	if !canRun(action) {
		return false
	}

	hasChild := false

	for _, q := range control.Checks {
		if _, ok := b.nodes[q.Mrn]; ok {
			n := b.nodes[q.Mrn]
			if n == nil {
				continue
			}
			qNode, ok := n.(*rpBuilderGenericQueryNode)
			if ok {
				b.addEdge(qNode.selectedCodeId, control.Mrn, b.actionToImpact(q.Mrn))
				hasChild = true
			}
		}
	}

	for _, q := range control.Queries {
		if _, ok := b.nodes[q.Mrn]; ok {
			n := b.nodes[q.Mrn]
			if n == nil {
				continue
			}
			qNode, ok := n.(*rpBuilderGenericQueryNode)
			if ok {
				b.addEdge(qNode.selectedCodeId, control.Mrn, &Impact{Scoring: ScoringSystem_IGNORE_SCORE, Action: Action_IGNORE})
				hasChild = true
			}
		}
	}

	for _, p := range control.Policies {
		if _, ok := b.nodes[p.Mrn]; ok {
			// Add the edge from the control to the policy
			b.addEdge(p.Mrn, control.Mrn, b.actionToImpact(p.Mrn))
			hasChild = true
		}
	}

	for _, c := range control.Controls {
		// We will just assume that the control is in the graph
		// If it's not, it will get filtered out later when we build
		// the resolved policy
		// Doing this so we don't need to topologically sort the dependency
		// tree for the controls
		b.addEdge(c.Mrn, control.Mrn, b.actionToImpact(c.Mrn))
		hasChild = true
	}

	if hasChild {
		// Add node for control
		b.addNode(&rpBuilderControlNode{controlMrn: control.Mrn})
	}

	return true
}

func (b *resolvedPolicyBuilder) actionToImpact(mrn string) *Impact {
	action := b.actionOverrides[mrn]
	if action == Action_IGNORE {
		return &Impact{
			Scoring: ScoringSystem_IGNORE_SCORE,
			Action:  Action_IGNORE,
		}
	}
	return nil
}

func addReportingJob(qrId string, qrIdIsMrn bool, uuid string, typ ReportingJob_Type, rp *ResolvedPolicy, allowMrns bool) *ReportingJob {
	if _, ok := rp.CollectorJob.ReportingJobs[uuid]; !ok {
		rp.CollectorJob.ReportingJobs[uuid] = &ReportingJob{
			QrId:       qrId,
			Uuid:       uuid,
			ChildJobs:  map[string]*Impact{},
			Datapoints: map[string]bool{},
			Type:       typ,
		}
		if qrIdIsMrn && allowMrns {
			rp.CollectorJob.ReportingJobs[uuid].Mrns = []string{qrId}
		}
	}
	return rp.CollectorJob.ReportingJobs[uuid]
}

func compileProps(query *Mquery, rp *ResolvedPolicy, data *rpBuilderData) (mqlc.PropsHandler, map[string]string, error) {
	var propTypes mqlc.SimpleProps
	var propToChecksums map[string]string
	if len(query.Props) != 0 {
		propTypes = make(mqlc.SimpleProps, len(query.Props))
		propToChecksums = make(map[string]string, len(query.Props))
		for j := range query.Props {
			prop := query.Props[j]

			// we only get this if there is an override higher up in the policy
			override, name, _ := data.propsCache.Get(prop.Mrn)
			if override != nil {
				prop = override
			}
			if name == "" {
				return nil, nil, errors.New("resolver> property mrn is empty for prop " + prop.Mrn + ", cannot compile query: " + prop.Mql)
			}
			if prop.CodeId == "" {
				return nil, nil, errors.New("resolver> property code id is empty for prop " + prop.Mrn + ", cannot compile query: " + prop.Mql)
			}

			executionQuery, dataChecksum, err := mquery2executionQuery(prop, nil, map[string]string{}, rp.CollectorJob, false, data.compilerConf)
			if err != nil {
				return nil, nil, errors.New("resolver> failed to compile query for MRN " + prop.Mrn + ": " + err.Error())
			}
			if dataChecksum == "" {
				return nil, nil, errors.New("property returns too many values, cannot determine entrypoint checksum: '" + prop.Mql + "'")
			}
			rp.ExecutionJob.Queries[prop.CodeId] = executionQuery

			propTypes[name] = &llx.Primitive{Type: prop.Type}
			propToChecksums[name] = dataChecksum
		}
	}
	return propTypes, propToChecksums, nil
}

// connectReportingJobNotifies adds the notifies and child jobs links in the reporting jobs
func connectReportingJobNotifies(child *ReportingJob, parent *ReportingJob, impact *Impact) {
	for _, n := range child.Notify {
		if n == parent.Uuid {
			fmt.Println("already connected")
		}
	}
	child.Notify = append(child.Notify, parent.Uuid)
	parent.ChildJobs[child.Uuid] = impact
}

// normalizeAction normalizes the action based on the group type and impact. We need to do this because
// we've had different ways of representing actions in the past and we need to normalize them to the current
func normalizeAction(groupType GroupType, action Action, impact *Impact) Action {
	switch groupType {
	case GroupType_DISABLE:
		return Action_DEACTIVATE
	case GroupType_OUT_OF_SCOPE_GROUP:
		return Action_OUT_OF_SCOPE
	case GroupType_IGNORED:
		return Action_IGNORE
	default:
		if impact != nil && impact.Scoring == ScoringSystem_IGNORE_SCORE {
			return Action_IGNORE
		}
		return action
	}
}

func isOverride(action Action, groupType GroupType) bool {
	return IsOverrideEntry(action, groupType)
}

// IsOverrideEntry reports whether a group entry only adjusts content that
// belongs to another policy instead of defining it.
//
// Compile, resolve and lint all have to agree on this. When they disagree an
// override either gets published as a definition of the check it meant to
// adjust, or gets dropped from the graph with nothing pulling it back in - both
// of which look like an overlay that silently does nothing
// (mondoohq/server#20175). It is exported because nexus needs the same
// predicate in its own pre-pass over bundle MRNs.
//
// GroupType_OVERRIDE is deliberately absent. The group type alone does not make
// an entry a reference - an entry with no action in an override group overrides
// nothing (normalizeAction returns UNSPECIFIED for it), so treating it as a
// reference would only strip it of the ability to define content while giving
// it nothing in return, and would reject it outright when no imported policy
// owns the uid. Overrides state their intent with an action; every override
// group in content and in the tests pairs the type with `action: modify`.
func IsOverrideEntry(action Action, groupType GroupType) bool {
	return action != Action_UNSPECIFIED ||
		groupType == GroupType_DISABLE ||
		groupType == GroupType_OUT_OF_SCOPE_GROUP ||
		groupType == GroupType_IGNORED
}
