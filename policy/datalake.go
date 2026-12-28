// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"
	"time"

	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/providers-sdk/v1/recording"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
	"go.mondoo.com/mql/types"
)

// DataLake provides additional database calls, that are not accessible to
// external users. We use them with specialized tools only. This limits the
// potential exposure to underlying data and reduces the surface for breaking
// changes.
type DataLake interface {
	// GetPolicyFilters retrieves the list of asset filters for a policy (fast)
	GetPolicyFilters(ctx context.Context, mrn string) ([]*Mquery, error)

	// QueryExists checks if the given MRN exists
	QueryExists(ctx context.Context, mrn string) (bool, error)
	// PolicyExists checks if the given MRN exists
	PolicyExists(ctx context.Context, mrn string) (bool, error)

	// GetQuery retrieves a given query
	GetQuery(ctx context.Context, mrn string) (*Mquery, error)
	// SetQuery stores a given query
	// Note: the query must be defined, it cannot be nil
	SetQuery(ctx context.Context, mrn string, query *Mquery) error

	// GetValidatedPolicy retrieves and if necessary updates the policy
	GetValidatedPolicy(ctx context.Context, mrn string) (*Policy, error)
	// DeletePolicy removes a given policy
	// Note: the MRN has to be valid
	DeletePolicy(ctx context.Context, mrn string) error
	// GetValidatedBundle retrieves and if necessary updates the policy bundle
	// Note: the checksum and graphchecksum of the policy must be computed to the right number
	GetValidatedBundle(ctx context.Context, mrn string) (*Bundle, error)

	// SetFramework stores a given framework in the data lake. Note: it does not
	// store any framework maps, there is a separate call for them.
	SetFramework(ctx context.Context, framework *Framework) error
	// SetFrameworkMaps stores a list of framework maps connecting frameworks
	// to policies.
	SetFrameworkMaps(ctx context.Context, ownerFramework string, maps []*FrameworkMap) error
	// GetFramework retrieves a framework from storage. This does not include
	// framework maps!
	GetFramework(ctx context.Context, mrn string) (*Framework, error)
	// GetFrameworkMaps retrieves a set of framework maps for a given framework
	// from the data lake. This doesn't include controls metadata. If there
	// are no framework maps for this MRN, it returns nil (no error).
	GetFrameworkMaps(ctx context.Context, mrn string) ([]*FrameworkMap, error)
	// MutateAssignments modifies a framework of a given asset.
	MutateAssignments(ctx context.Context, mutation *AssetMutation, createIfMissing bool) error

	// GetRawPolicy retrieves the policy without fixing any invalidations (fast)
	GetRawPolicy(ctx context.Context, mrn string) (*Policy, error)
	// SetPolicy stores a given policy in the data lake
	SetPolicy(ctx context.Context, policy *Policy, recalculateAt *time.Time, filters []*Mquery) error
	// SetRiskFactor creates and stores a risk factor
	SetRiskFactor(ctx context.Context, ownerMrn string, riskFactor *RiskFactor) error

	// List all policies for a given owner
	// Note: Owner MRN is required
	ListPolicies(ctx context.Context, ownerMrn string, name string) ([]*Policy, error)

	// DeprecatedV8_MutatePolicy modifies a policy. If it does not find the policy, and if the
	// caller chooses to, it will treat the MRN as an asset and create it + its policy.
	// Deprecated for MutateAssignment.
	DeprecatedV8_MutatePolicy(ctx context.Context, mutation *PolicyMutationDelta, createIfMissing bool) (*Policy, error)
	// SetProps will override properties for a given entity (asset, space, org)
	SetProps(ctx context.Context, req *PropsReq) error
	// SetAssetResolvedPolicy sets and initialized all fields for an asset's resolved policy
	SetAssetResolvedPolicy(ctx context.Context, assetMrn string, resolvedPolicy *ResolvedPolicy, version ResolvedPolicyVersion) error

	// CachedResolvedPolicy returns the resolved policy if it exists
	CachedResolvedPolicy(ctx context.Context, policyMrn string, assetFilterChecksum string, version ResolvedPolicyVersion) (*ResolvedPolicy, error)
	// GetResolvedPolicy returns the resolved policy for a given asset
	GetResolvedPolicy(ctx context.Context, assetMrn string) (*ResolvedPolicy, error)
	// ResolveQuery looks up a given query and caches it for later access (optional)
	ResolveQuery(ctx context.Context, mrn string) (*Mquery, error)
	// SetResolvedPolicy to the data store; cached indicates if it was cached from
	// upstream, thus preventing any attempts of resolving it in the client
	SetResolvedPolicy(ctx context.Context, mrn string, resolvedPolicy *ResolvedPolicy, version ResolvedPolicyVersion, cached bool) error

	// GetScore retrieves one score for an asset
	GetScore(ctx context.Context, assetMrn string, scoreID string) (*Score, error)
	// GetScoredRisks retrieves risk scores for an asset
	GetScoredRisks(ctx context.Context, assetMrn string) (*ScoredRiskFactors, error)
	// UpdateScores sets the given scores and returns a list of updated IDs
	UpdateScores(ctx context.Context, assetMrn string, scores []*Score) (map[string]struct{}, error)
	// UpdateData sets the list of data value for a given asset and returns a list of updated IDs
	UpdateData(ctx context.Context, assetMrn string, data map[string]*llx.Result) (map[string]types.Type, error)
	// UpdateRisks sets the given risks and returns any that were updated
	UpdateRisks(ctx context.Context, assetMrn string, data []*ScoredRiskFactor) (map[string]struct{}, error)
	// GetResources retrieves previously stored resources about an asset
	GetResources(ctx context.Context, assetMrn string, req []*recording.ResourceDataReq) ([]*llx.ResourceRecording, error)
	// UpdateResources stores resources recording data for a given asset
	UpdateResources(ctx context.Context, assetMrn string, resourcesRecording map[string]*llx.ResourceRecording) error

	// GetReport retrieves all scores and data for a given asset
	GetReport(ctx context.Context, assetMrn string, qrID string) (*Report, error)

	// EnsureAsset makes sure an asset with mrn exists
	EnsureAsset(ctx context.Context, mrn string) error

	// SetAssetFilters records the asset filters the scanner sent to
	// ResolveAndUpdateJobs for assetMrn. Implementations that don't need
	// to retain this (e.g. the server's persistent datalake) can return nil.
	// The cnspec client-side datalake persists the filter code_ids when a
	// scan database is being captured, so offline replay can call
	// ResolveAndUpdateJobs without re-deriving the filter set.
	SetAssetFilters(ctx context.Context, assetMrn string, filters *Mqueries) error
}

// FindingSource is one finding source a scan observed (see FindingsStore).
// Complete reports that every query stating findings for the source ran
// without error and every one of its findings could be read, so the scan
// speaks for all of the source's findings on the asset and an importer may
// close the earlier ones it no longer lists.
//
// Kind says which kind of document the entry is about. Completeness is per
// kind: a scan that is complete for a source's findings says nothing about
// that source's vulnerabilities.
type FindingSource struct {
	Source   string
	Complete bool
	// Kind is FindingKindFinding when unset.
	Kind FindingKind
}

// FindingKind tells the two documents a fex.FindingDocument can hold apart.
// A scan file stores both in one table and keys them by kind.
type FindingKind uint8

const (
	// FindingKindFinding is a FindingExchange. It is the zero value.
	FindingKindFinding FindingKind = iota
	// FindingKindVulnerability is a VulnerabilityExchange.
	FindingKindVulnerability
)

// String is the kind as a scan file stores it.
func (k FindingKind) String() string {
	switch k {
	case FindingKindFinding:
		return "finding"
	case FindingKindVulnerability:
		return "vulnerability"
	}
	return ""
}

// ParseFindingKind reads a kind as a scan file stores it. It reports false
// for a kind this build does not know, which a reader skips.
func ParseFindingKind(s string) (FindingKind, bool) {
	switch s {
	case "finding":
		return FindingKindFinding, true
	case "vulnerability":
		return FindingKindVulnerability, true
	}
	return 0, false
}

// FindingDocumentKey returns the scan file key of a document: its kind, the
// name of its source and its id. It reports false for a document that holds
// neither a finding nor a vulnerability.
func FindingDocumentKey(doc *fex.FindingDocument) (kind FindingKind, source string, id string, ok bool) {
	switch {
	case doc.GetFex() != nil:
		f := doc.GetFex()
		return FindingKindFinding, f.GetSource().GetName(), f.GetId(), true
	case doc.GetVex() != nil:
		v := doc.GetVex()
		return FindingKindVulnerability, v.GetSource().GetName(), v.GetId(), true
	}
	return 0, "", "", false
}

// FindingsStore is implemented by a DataLake that keeps the findings a
// scan's queries state with the finding.exchange resource (the cnspec
// client-side datalake, when it writes a scan database). It is a separate,
// optional interface so that other DataLake implementations need no change;
// a scanner checks for it and for KeepsFindings before converting anything.
type FindingsStore interface {
	// KeepsFindings reports whether findings written for assetMrn are kept.
	KeepsFindings(assetMrn string) bool
	// WriteFindings stores a batch of documents. Each carries a
	// FindingExchange or a VulnerabilityExchange. It may be called many times
	// per scan; a document whose source, kind and id were already written in
	// this scan is ignored.
	WriteFindings(ctx context.Context, assetMrn string, findings []*fex.FindingDocument) error
	// WriteFindingSources records the finding sources the scan observed. It
	// may be called many times per scan; a source stays complete only if
	// every write for it said complete.
	WriteFindingSources(ctx context.Context, assetMrn string, sources []FindingSource) error
}
