// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"errors"
	"maps"
	"slices"
	"sync"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/mvd"
)

var _ VulnReporter = &AggregateReporter{}

type AggregateReporter struct {
	mu               sync.Mutex
	assets           map[string]*inventory.Asset
	assetReports     map[string]*policy.Report
	assetVulnReports map[string]*mvd.VulnReport
	vulnAssessments  map[string]*policy.VulnAssessment
	assetErrors      map[string]error
	bundle           *policy.Bundle
	resolvedPolicies map[string]*policy.ResolvedPolicy
	exceptions       map[string]*policy.ExceptionDecisions
	worstScore       *policy.Score
	worstCheckScore  *policy.Score
}

func NewAggregateReporter() *AggregateReporter {
	return &AggregateReporter{
		assets:           make(map[string]*inventory.Asset),
		assetReports:     map[string]*policy.Report{},
		assetErrors:      map[string]error{},
		resolvedPolicies: map[string]*policy.ResolvedPolicy{},
		assetVulnReports: map[string]*mvd.VulnReport{},
		vulnAssessments:  map[string]*policy.VulnAssessment{},
		exceptions:       map[string]*policy.ExceptionDecisions{},
	}
}

func (r *AggregateReporter) AddBundle(bundle *policy.Bundle) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.bundle == nil {
		r.bundle = bundle
		return
	}
	r.bundle = policy.Merge(r.bundle, bundle)
}

func (r *AggregateReporter) AddReport(asset *inventory.Asset, results *AssetReport) {
	log.Debug().Str("asset", asset.Name).Msg("add scan result to report")

	r.mu.Lock()
	defer r.mu.Unlock()
	r.assets[asset.Mrn] = snapshotAsset(asset)
	r.assetReports[asset.Mrn] = results.Report
	r.resolvedPolicies[asset.Mrn] = results.ResolvedPolicy
	if results.ExceptionDecisions != nil {
		r.exceptions[asset.Mrn] = results.ExceptionDecisions
	}

	r.worstScore = lowerScore(r.worstScore, results.Report.GetScore())
	r.worstCheckScore = lowerScore(r.worstCheckScore, policy.WorstCheckScore(results.ResolvedPolicy, results.Report))
}

func (r *AggregateReporter) AddVulnResult(asset *inventory.Asset, assessment *policy.VulnAssessment, vulnReport *mvd.VulnReport) {
	if assessment == nil {
		return
	}
	log.Debug().Str("asset", asset.Name).Str("state", assessment.State.String()).Msg("add vulnerability result to report")

	r.mu.Lock()
	defer r.mu.Unlock()
	r.assets[asset.Mrn] = snapshotAsset(asset)
	r.vulnAssessments[asset.Mrn] = assessment
	if vulnReport != nil {
		r.assetVulnReports[asset.Mrn] = vulnReport
	}
}

func (r *AggregateReporter) AddScanError(asset *inventory.Asset, err error) {
	log.Debug().Err(err).Str("asset", asset.Name).Msg("add scan error to report")
	if llx.KindOf(err) == llx.ErrorKind_ERROR_KIND_TOO_MANY_REQUESTS && pullsFromRegistry(asset) {
		log.Warn().Msg("container registry rate limit reached. Configure registry credentials to authenticate and increase your pull rate limit. See https://www.docker.com/increase-rate-limit")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.assets[asset.Mrn] = snapshotAsset(asset)
	r.assetErrors[asset.Mrn] = err
}

// pullsFromRegistry reports whether scanning asset pulls an image from a
// container registry, where a rate limit usually means anonymous pulls.
func pullsFromRegistry(asset *inventory.Asset) bool {
	for _, conn := range asset.GetConnections() {
		switch conn.GetType() {
		case "docker-image", "docker-registry", "container-registry", "registry-image":
			return true
		}
	}
	return false
}

func snapshotAsset(asset *inventory.Asset) *inventory.Asset {
	if asset == nil {
		return nil
	}
	snapshot := &inventory.Asset{Id: asset.Id, Mrn: asset.Mrn, Name: asset.Name,
		PlatformIds: slices.Clone(asset.PlatformIds), State: asset.State,
		Labels: maps.Clone(asset.Labels), Annotations: maps.Clone(asset.Annotations),
		Options: maps.Clone(asset.Options), IdDetector: slices.Clone(asset.IdDetector),
		Category: asset.Category, ManagedBy: asset.ManagedBy, Url: asset.Url,
		KindString: asset.KindString, Fqdn: asset.Fqdn, TraceId: asset.TraceId}
	if asset.Platform != nil {
		snapshot.Platform = asset.Platform.CloneVT()
	}
	if len(asset.Relationships) > 0 {
		snapshot.Relationships = make([]*inventory.AssetRelationship, 0, len(asset.Relationships))
		for _, relationship := range asset.Relationships {
			if relationship == nil {
				continue
			}
			snapshotRelationship := &inventory.AssetRelationship{
				ResourceType: relationship.ResourceType,
				ResourceId:   relationship.ResourceId,
			}
			if related := relationship.Asset; related != nil {
				snapshotRelationship.Asset = &inventory.Asset{
					Id:   related.Id,
					Mrn:  related.Mrn,
					Name: related.Name,
				}
			}
			snapshot.Relationships = append(snapshot.Relationships, snapshotRelationship)
		}
	}
	return snapshot
}

func (r *AggregateReporter) Reports() *ScanResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	errors := make(map[string]string, len(r.assetErrors))
	var errorDetails map[string]*llx.ErrorDetail
	var errorCodes map[string]string
	// The maps hold one entry per asset, so an asset counts once however
	// often it was reported.
	outcome := scanOutcome{scanned: len(r.assetReports)}
	for k, v := range r.assetErrors {
		outcome.addError(v)
		errors[k] = v.Error()
		if detail := llx.ErrorDetailOf(v); detail != nil {
			if errorDetails == nil {
				errorDetails = map[string]*llx.ErrorDetail{}
			}
			errorDetails[k] = detail
		}
		if code := errorCodeOf(v); code != "" {
			if errorCodes == nil {
				errorCodes = map[string]string{}
			}
			errorCodes[k] = code
		}
	}

	return &ScanResult{
		Ok:              outcome.ok(),
		WorstScore:      r.worstScore,
		WorstCheckScore: r.worstCheckScore,
		Result: &ScanResult_Full{
			Full: &policy.ReportCollection{
				Assets:             r.assets,
				Reports:            r.assetReports,
				Errors:             errors,
				ErrorDetails:       errorDetails,
				ErrorCodes:         errorCodes,
				Bundle:             r.bundle,
				ResolvedPolicies:   r.resolvedPolicies,
				VulnReports:        r.assetVulnReports,
				VulnAssessments:    r.vulnAssessments,
				ExceptionDecisions: r.exceptions,
			},
		},
	}
}

func (r *AggregateReporter) AccumulatedBytes() (reports, resolvedPolicies, vulnReports, assets int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rpt := range r.assetReports {
		reports += rpt.SizeVT()
	}
	for _, rp := range r.resolvedPolicies {
		resolvedPolicies += rp.SizeVT()
	}
	for _, vr := range r.assetVulnReports {
		vulnReports += vr.SizeVT()
	}
	for _, a := range r.assets {
		assets += a.SizeVT()
	}
	return
}

func (r *AggregateReporter) Error() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return errors.Join(slices.Collect(maps.Values(r.assetErrors))...)
}
