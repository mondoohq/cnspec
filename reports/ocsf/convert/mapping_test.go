// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package convert

import (
	"encoding/json"
	"maps"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
	"go.mondoo.com/cnspec/reports/ocsf"
)

func TestCappedValues(t *testing.T) {
	small := map[string]string{"b": "2", "a": "1"}
	assert.Equal(t, small, maps.Collect(cappedValues(small, "label")))

	large := map[string]string{"z": "last"}
	for i := range 10 {
		large["k"+strconv.Itoa(i)] = strings.Repeat("x", 2*maxUnmappedBytes)
	}
	got := maps.Collect(cappedValues(large, "label"))
	size := 0
	for k, v := range got {
		size += len(k) + len(v)
	}
	assert.LessOrEqual(t, size, maxAssetValuesBytes)
	assert.True(t, strings.HasSuffix(got["k0"], "label truncated"))
	assert.Equal(t, "last", got["z"], "a small value after the large ones still fits")
}

// A Splunk HTTP Event Collector rejects an event over roughly 1 MB.
func TestEventsStayBelowTheCollectorLimit(t *testing.T) {
	huge := strings.Repeat("x", 2<<20)
	report := reportfixture.Sample()
	report.Errors = map[string]string{}
	for mrn, asset := range report.Assets {
		asset.Labels = map[string]string{"a": huge, "b": huge}
		asset.Annotations = map[string]string{"c": huge, "d": huge}
		report.Errors[mrn] = huge
		for _, score := range report.Reports[mrn].Scores {
			score.Message = huge
		}
	}

	for _, findings := range []ocsf.FindingClasses{ocsf.FindingsCompliance, ocsf.FindingsDetection} {
		events, err := convertAt(report, Options{Findings: findings}, fixedScanTime)
		require.NoError(t, err)
		checked := 0
		check := func(event any) {
			raw, err := json.Marshal(event)
			require.NoError(t, err)
			assert.Less(t, len(raw), 1_000_000)
			checked++
		}
		for _, e := range events.InventoryInfos {
			check(e)
		}
		for _, e := range events.ComplianceFindings {
			check(e)
		}
		for _, e := range events.DetectionFindings {
			check(e)
		}
		assert.Greater(t, checked, 2)
	}
}
