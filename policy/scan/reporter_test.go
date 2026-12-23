// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"errors"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
)

func TestLowerScore(t *testing.T) {
	rated := func(v uint32) *policy.Score {
		return &policy.Score{Type: policy.ScoreType_Result, Value: v, ScoreCompletion: 100}
	}
	low, high, tie := rated(40), rated(90), rated(40)

	cases := []struct {
		name    string
		current *policy.Score
		next    *policy.Score
		want    *policy.Score
	}{
		{name: "both nil", want: nil},
		{name: "first rated score is taken", next: low, want: low},
		{name: "nil next keeps current", current: low, want: low},
		{name: "lower next replaces current", current: high, next: low, want: low},
		{name: "higher next keeps current", current: low, next: high, want: low},
		{name: "equal value keeps current", current: tie, next: low, want: tie},
		{name: "unscored next is skipped", current: high, next: &policy.Score{Type: policy.ScoreType_Unscored, ScoreCompletion: 100}, want: high},
		{name: "unknown next is skipped", current: high, next: &policy.Score{Type: policy.ScoreType_Unknown}, want: high},
		{name: "incomplete result is unrated and skipped", current: high, next: &policy.Score{Type: policy.ScoreType_Result, Value: 0, ScoreCompletion: 0}, want: high},
		{name: "unrated next with nil current stays nil", next: &policy.Score{Type: policy.ScoreType_Unscored}, want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Same(t, tc.want, lowerScore(tc.current, tc.next))
		})
	}

	t.Run("error and skip scores count by value like GetWorstScore", func(t *testing.T) {
		errScore := &policy.Score{Type: policy.ScoreType_Error, Value: 0, ScoreCompletion: 100}
		assert.Same(t, errScore, lowerScore(high, errScore))

		skip := &policy.Score{Type: policy.ScoreType_Skip, Value: 100, ScoreCompletion: 100}
		assert.Same(t, low, lowerScore(low, skip))
	})
}

// AddReport must not panic on a result without a report or without a score,
// and must leave the worst score alone. Reading the score through GetScore
// keeps a nil Report from dereferencing.
func TestReporters_AddReportWithoutScore(t *testing.T) {
	for name, r := range map[string]Reporter{
		"aggregate": NewAggregateReporter(),
		"error":     NewErrorReporter(),
		"noop":      NewNoOpReporter(),
	} {
		t.Run(name, func(t *testing.T) {
			r.AddReport(&inventory.Asset{Mrn: "//assets/rated"}, &AssetReport{Report: &policy.Report{Score: &policy.Score{Type: policy.ScoreType_Result, Value: 70, ScoreCompletion: 100}}})
			assert.NotPanics(t, func() {
				r.AddReport(&inventory.Asset{Mrn: "//assets/noreport"}, &AssetReport{})
				r.AddReport(&inventory.Asset{Mrn: "//assets/noscore"}, &AssetReport{Report: &policy.Report{}})
			})

			res := r.Reports()
			assert.True(t, res.Ok)
			if assert.NotNil(t, res.WorstScore) {
				assert.Equal(t, uint32(70), res.WorstScore.Value)
			}
		})
	}
}

// Assets that could not be connected have no MRN, and can share a name. Each of
// them is in the report.
func TestReporters_ScanErrorsOfAssetsWithoutMRN(t *testing.T) {
	broken := []*inventory.Asset{
		{Name: "web", PlatformIds: []string{"//id/1"}},
		{Name: "web", PlatformIds: []string{"//id/2"}},
		{Name: "web"}, {Name: "web"}, {}, {},
	}
	agg, errs := NewAggregateReporter(), NewErrorReporter()
	for i, asset := range broken {
		for range 2 { // the same asset again keeps its entry
			agg.AddScanError(asset, errors.New("boom "+strconv.Itoa(i)))
			errs.AddScanError(asset, errors.New("boom "+strconv.Itoa(i)))
		}
	}

	full := agg.Reports().GetFull()
	assert.Len(t, full.Assets, len(broken))
	assert.Len(t, full.Errors, len(broken))
	assert.Equal(t, "boom 1", full.Errors["//id/2"])
	assert.Equal(t, "boom 2", full.Errors["web"])
	assert.Equal(t, "boom 3", full.Errors["web (2)"])
	assert.NotContains(t, full.Errors, "")

	assert.Len(t, errs.Reports().GetErrors().Errors, len(broken))
}
