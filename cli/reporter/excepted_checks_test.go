// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/utils/iox"
)

// exceptedChecksScan is a recorded scan of three failing checks: one scored,
// one set to preview on the check itself, and one in a policy set to preview
// as a whole. The compact output lists the last two under Exceptions, and
// --risk-threshold does not count them.
func exceptedChecksScan(t *testing.T) *policy.ReportCollection {
	t.Helper()
	yr, err := reportfixture.ExceptedChecksScan()
	require.NoError(t, err)
	return yr
}

// Every structured format tells an excepted failure apart from a scored one,
// the same distinction the compact output and the exit code make.
func TestExceptedChecksAreMarkedInEveryFormat(t *testing.T) {
	scored := reportfixture.ExceptedCheckScored
	preview := reportfixture.ExceptedCheckPreview
	previewPolicy := reportfixture.ExceptedCheckPreviewPolicy

	t.Run("json-v2", func(t *testing.T) {
		report, err := ConvertToProto(exceptedChecksScan(t))
		require.NoError(t, err)
		require.Len(t, report.Scores, 1)
		for _, scores := range report.Scores {
			require.Contains(t, scores.Values, scored)
			require.Contains(t, scores.Values, preview)
			require.Contains(t, scores.Values, previewPolicy)

			// The status stays the outcome; excepted is a field of its own, so
			// a consumer that reads status sees what it saw before.
			for _, mrn := range []string{scored, preview, previewPolicy} {
				assert.Equal(t, "fail", scores.Values[mrn].Status, mrn)
			}
			assert.False(t, scores.Values[scored].Excepted)
			assert.True(t, scores.Values[preview].Excepted)
			assert.True(t, scores.Values[previewPolicy].Excepted)
		}

		raw, err := report.ToJSON()
		require.NoError(t, err)
		var out struct {
			Scores map[string]struct {
				Values map[string]map[string]any `json:"values"`
			} `json:"scores"`
		}
		require.NoError(t, json.Unmarshal(raw, &out))
		for _, scores := range out.Scores {
			assert.NotContains(t, scores.Values[scored], "excepted", "a check that is not excepted keeps today's shape")
			assert.Equal(t, true, scores.Values[preview]["excepted"])
		}
	})

	t.Run("json", func(t *testing.T) {
		buf := bytes.Buffer{}
		require.NoError(t, ConvertToJSON(exceptedChecksScan(t), &iox.IOWriter{Writer: &buf}))
		require.True(t, json.Valid(buf.Bytes()), buf.String())
		var out struct {
			Scores map[string]map[string]map[string]any `json:"scores"`
		}
		require.NoError(t, json.Unmarshal(buf.Bytes(), &out))
		require.Len(t, out.Scores, 1)
		for _, scores := range out.Scores {
			for _, mrn := range []string{scored, preview, previewPolicy} {
				require.Contains(t, scores, mrn)
				assert.Equal(t, "fail", scores[mrn]["status"], mrn)
			}
			assert.NotContains(t, scores[scored], "excepted")
			assert.Equal(t, true, scores[preview]["excepted"])
			assert.Equal(t, true, scores[previewPolicy]["excepted"])
		}
	})

	t.Run("csv", func(t *testing.T) {
		records := renderCSV(t, exceptedChecksScan(t))
		require.Equal(t, "Excepted", records[0][len(records[0])-1])
		rows := rowsByCheck(t, records)
		require.Len(t, rows, 3)
		excepted := func(check string) string {
			row := rows[check]
			require.NotNil(t, row, check)
			return row[len(row)-1]
		}
		assert.Equal(t, "false", excepted(scored))
		assert.Equal(t, "true", excepted(preview))
		assert.Equal(t, "true", excepted(previewPolicy))
		for _, mrn := range []string{scored, preview, previewPolicy} {
			assert.Equal(t, "fail", rows[mrn][6], "Status keeps the outcome")
		}
	})

	t.Run("junit", func(t *testing.T) {
		buf := bytes.Buffer{}
		require.NoError(t, ConvertToJunit(exceptedChecksScan(t), &iox.IOWriter{Writer: &buf}, false))
		var suites struct {
			Suites []struct {
				Tests    int `xml:"tests,attr"`
				Failures int `xml:"failures,attr"`
				Cases    []struct {
					Name    string    `xml:"name,attr"`
					Failure *struct{} `xml:"failure"`
					Skipped *struct {
						Message string `xml:"message,attr"`
					} `xml:"skipped"`
				} `xml:"testcase"`
			} `xml:"testsuite"`
		}
		require.NoError(t, xml.Unmarshal(buf.Bytes(), &suites), buf.String())
		require.NotEmpty(t, suites.Suites)
		suite := suites.Suites[0]
		assert.Equal(t, 3, suite.Tests)
		assert.Equal(t, 1, suite.Failures, "only the scored check counts as a failure")

		outcome := map[string]string{}
		for _, c := range suite.Cases {
			switch {
			case c.Failure != nil:
				outcome[c.Name] = "failure"
			case c.Skipped != nil:
				outcome[c.Name] = "skipped: " + c.Skipped.Message
			default:
				outcome[c.Name] = "pass"
			}
		}
		assert.Equal(t, map[string]string{
			"Check Scored":         "failure",
			"Check Preview":        "skipped: excepted",
			"Check Preview Policy": "skipped: excepted",
		}, outcome)
	})

	t.Run("sarif", func(t *testing.T) {
		report := toSarif(t, exceptedChecksScan(t))
		require.Len(t, report.Runs, 1)
		run := report.Runs[0]

		suppressed := map[string]bool{}
		for _, result := range run.Results {
			id := *result.RuleID
			require.NotNil(t, result.Kind, id)
			assert.Equal(t, "fail", *result.Kind, id)
			if len(result.Suppressions) == 0 {
				suppressed[id] = false
				continue
			}
			require.Len(t, result.Suppressions, 1, id)
			s := result.Suppressions[0]
			assert.Equal(t, "external", s.Kind, id)
			require.NotNil(t, s.Status, id)
			assert.Equal(t, "accepted", *s.Status, id)
			require.NotNil(t, s.Justification, id)
			assert.NotEmpty(t, *s.Justification, id)
			suppressed[id] = true
		}
		assert.Equal(t, map[string]bool{
			"check-scored":         false,
			"check-preview":        true,
			"check-preview-policy": true,
		}, suppressed)

		assert.EqualValues(t, 3, run.Properties["checksTotal"])
		assert.EqualValues(t, 1, run.Properties["checksFailed"])
		assert.EqualValues(t, 2, run.Properties["checksExcepted"])
	})

	// The SARIF schema types a suppression's location as an object and its
	// guid as a string; null is neither, and a validating consumer rejects the
	// file. cnspec sets neither field, so neither may be written.
	t.Run("sarif suppressions have no null fields", func(t *testing.T) {
		buf := bytes.Buffer{}
		require.NoError(t, ConvertToSarif(exceptedChecksScan(t), &iox.IOWriter{Writer: &buf}))
		var doc struct {
			Runs []struct {
				Results []struct {
					Suppressions []map[string]any `json:"suppressions"`
				} `json:"results"`
			} `json:"runs"`
		}
		require.NoError(t, json.Unmarshal(buf.Bytes(), &doc))
		n := 0
		for _, run := range doc.Runs {
			for _, result := range run.Results {
				for _, s := range result.Suppressions {
					n++
					for k, v := range s {
						assert.NotNil(t, v, "suppression field %q is null", k)
					}
				}
			}
		}
		assert.Equal(t, 2, n)
	})
}
