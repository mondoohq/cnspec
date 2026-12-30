// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/cli/printer"
	"go.mondoo.com/mql/cli/theme/colors"
	"go.mondoo.com/mql/utils/iox"
)

// exceptedChecksScan is a recorded scan of four failing checks: one scored,
// one set to preview on the check itself, one in a policy set to preview as a
// whole, and one in a group of type ignored. The last three are excepted:
// --risk-threshold does not count them.
func exceptedChecksScan(t *testing.T) *policy.ReportCollection {
	t.Helper()
	yr, err := reportfixture.ExceptedChecksScan()
	require.NoError(t, err)
	return yr
}

// Every structured format tells an excepted failure apart from a scored one,
// the same distinction the compact output and the exit code make, and says
// why it is excepted: a check in preview reads as preview in each of them.
func TestExceptedChecksAreMarkedInEveryFormat(t *testing.T) {
	scored := reportfixture.ExceptedCheckScored
	preview := reportfixture.ExceptedCheckPreview
	previewPolicy := reportfixture.ExceptedCheckPreviewPolicy
	ignored := reportfixture.ExceptedCheckIgnored
	all := []string{scored, preview, previewPolicy, ignored}

	t.Run("json-v2", func(t *testing.T) {
		report, err := ConvertToProto(exceptedChecksScan(t))
		require.NoError(t, err)
		require.Len(t, report.Scores, 1)
		for _, scores := range report.Scores {
			for _, mrn := range all {
				require.Contains(t, scores.Values, mrn)
				// The status stays the outcome; excepted is a field of its
				// own, so a consumer that reads status sees what it saw
				// before.
				assert.Equal(t, "fail", scores.Values[mrn].Status, mrn)
			}
			assert.False(t, scores.Values[scored].Excepted)
			assert.True(t, scores.Values[preview].Excepted)
			assert.True(t, scores.Values[previewPolicy].Excepted)
			assert.True(t, scores.Values[ignored].Excepted)

			assert.Empty(t, scores.Values[scored].Exception)
			assert.Equal(t, "preview", scores.Values[preview].Exception)
			assert.Equal(t, "preview", scores.Values[previewPolicy].Exception)
			assert.Equal(t, "ignored", scores.Values[ignored].Exception)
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
			assert.NotContains(t, scores.Values[scored], "exception")
			assert.Equal(t, true, scores.Values[preview]["excepted"])
			assert.Equal(t, "preview", scores.Values[preview]["exception"])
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
			for _, mrn := range all {
				require.Contains(t, scores, mrn)
				assert.Equal(t, "fail", scores[mrn]["status"], mrn)
			}
			assert.NotContains(t, scores[scored], "excepted")
			assert.NotContains(t, scores[scored], "exception")
			for mrn, reason := range map[string]string{preview: "preview", previewPolicy: "preview", ignored: "ignored"} {
				assert.Equal(t, true, scores[mrn]["excepted"], mrn)
				assert.Equal(t, reason, scores[mrn]["exception"], mrn)
			}
		}
	})

	t.Run("csv", func(t *testing.T) {
		records := renderCSV(t, exceptedChecksScan(t))
		header := records[0]
		require.Equal(t, []string{"Excepted", "Exception"}, header[len(header)-2:])
		rows := rowsByCheck(t, records)
		require.Len(t, rows, 4)
		last2 := func(check string) []string {
			row := rows[check]
			require.NotNil(t, row, check)
			return row[len(row)-2:]
		}
		assert.Equal(t, []string{"false", ""}, last2(scored))
		assert.Equal(t, []string{"true", "preview"}, last2(preview))
		assert.Equal(t, []string{"true", "preview"}, last2(previewPolicy))
		assert.Equal(t, []string{"true", "ignored"}, last2(ignored))
		for _, mrn := range all {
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
		assert.Equal(t, 4, suite.Tests)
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
			"Check Preview":        "skipped: excepted: preview",
			"Check Preview Policy": "skipped: excepted: preview",
			"Check Ignored":        "skipped: excepted: ignored",
		}, outcome)
	})

	t.Run("sarif", func(t *testing.T) {
		report := toSarif(t, exceptedChecksScan(t))
		require.Len(t, report.Runs, 1)
		run := report.Runs[0]

		suppressed := map[string]string{}
		for _, result := range run.Results {
			id := *result.RuleID
			require.NotNil(t, result.Kind, id)
			assert.Equal(t, "fail", *result.Kind, id)
			if len(result.Suppressions) == 0 {
				suppressed[id] = ""
				assert.NotContains(t, result.Properties, "exception", id)
				continue
			}
			require.Len(t, result.Suppressions, 1, id)
			s := result.Suppressions[0]
			assert.Equal(t, "external", s.Kind, id)
			require.NotNil(t, s.Status, id)
			assert.Equal(t, "accepted", *s.Status, id)
			require.NotNil(t, s.Justification, id)
			reason, _ := result.Properties["exception"].(string)
			require.NotEmpty(t, reason, id)
			assert.Contains(t, *s.Justification, reason, "the justification names the exception")
			suppressed[id] = reason
		}
		assert.Equal(t, map[string]string{
			"check-scored":         "",
			"check-preview":        "preview",
			"check-preview-policy": "preview",
			"check-ignored":        "ignored",
		}, suppressed)

		assert.EqualValues(t, 4, run.Properties["checksTotal"])
		assert.EqualValues(t, 1, run.Properties["checksFailed"])
		assert.EqualValues(t, 3, run.Properties["checksExcepted"])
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
		assert.Equal(t, 3, n)
	})
}

// The compact output lists failing checks in preview under a section of their
// own, apart from the checks excepted for other reasons.
func TestExceptedChecksCompactListsPreviewApart(t *testing.T) {
	buf := bytes.Buffer{}
	rr := &defaultReporter{
		Reporter: &Reporter{
			Conf:          defaultPrintConfig(),
			Printer:       &printer.DefaultPrinter,
			Colors:        &colors.DefaultColorTheme,
			RiskThreshold: DEFAULT_RISK_THRESHOLD,
		},
		output: &iox.IOWriter{Writer: &buf},
		data:   exceptedChecksScan(t),
	}
	require.NoError(t, rr.print())

	sections := map[string][]string{}
	section := ""
	for line := range strings.Lines(ansiEscape.ReplaceAllString(buf.String(), "")) {
		line = strings.TrimSpace(line)
		if strings.HasSuffix(line, ":") && !strings.Contains(line, " ") {
			section = strings.TrimSuffix(line, ":")
			continue
		}
		if i := strings.Index(line, "Check "); i >= 0 && strings.HasPrefix(line, "✕") {
			sections[section] = append(sections[section], line[i:])
		}
	}
	assert.Equal(t, map[string][]string{
		"Failing":    {"Check Scored"},
		"Preview":    {"Check Preview", "Check Preview Policy"},
		"Exceptions": {"Check Ignored"},
	}, sections, buf.String())
}
