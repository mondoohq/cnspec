// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/cli/printer"
	"go.mondoo.com/mql/cli/theme/colors"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/utils/iox"
)

// Two checks with identical MQL compile to the same code id, and the executor
// runs that code once. The reporters named each code id by a single query
// (the last one in the bundle), so only one of the checks was reported and
// the other one had no result at all. The bundle also holds a third query with
// the same MQL that was not resolved for the asset (as a Windows twin of a
// Linux query would be); it must not be reported.
func identicalChecksReport() *policy.ReportCollection {
	const (
		assetMrn = "//assets/asset1"
		codeId   = "shared-code-id"
		checkA   = "//queries/check-a"
		checkB   = "//queries/check-b"
	)
	return &policy.ReportCollection{
		Assets: map[string]*inventory.Asset{assetMrn: {Mrn: assetMrn, Name: "asset1"}},
		Bundle: &policy.Bundle{Queries: []*policy.Mquery{
			{Mrn: checkA, CodeId: codeId, Mql: `asset.name != ""`},
			{Mrn: checkB, CodeId: codeId, Mql: `asset.name != ""`},
			{Mrn: "//queries/other-platform", CodeId: codeId, Mql: `asset.name != ""`},
		}},
		ResolvedPolicies: map[string]*policy.ResolvedPolicy{assetMrn: {
			ExecutionJob: &policy.ExecutionJob{Queries: map[string]*policy.ExecutionQuery{codeId: {}}},
			CollectorJob: &policy.CollectorJob{ReportingJobs: map[string]*policy.ReportingJob{
				"rj-a": {Uuid: "rj-a", QrId: checkA, Type: policy.ReportingJob_CHECK},
				"rj-b": {Uuid: "rj-b", QrId: checkB, Type: policy.ReportingJob_CHECK},
			}},
		}},
		Reports: map[string]*policy.Report{assetMrn: {Scores: map[string]*policy.Score{
			codeId: {QrId: codeId, Type: policy.ScoreType_Result, Value: 100, ScoreCompletion: 100},
		}}},
	}
}

func TestIdenticalChecksAreAllReported(t *testing.T) {
	t.Run("proto", func(t *testing.T) {
		report, err := ConvertToProto(identicalChecksReport())
		require.NoError(t, err)
		values := report.Scores["//assets/asset1"].Values
		require.Contains(t, values, "//queries/check-a")
		require.Contains(t, values, "//queries/check-b")
		assert.Equal(t, "pass", values["//queries/check-a"].Status)
		assert.Equal(t, "pass", values["//queries/check-b"].Status)
		assert.NotContains(t, values, "//queries/other-platform")
	})

	t.Run("json", func(t *testing.T) {
		buf := bytes.Buffer{}
		require.NoError(t, ConvertToJSON(identicalChecksReport(), &iox.IOWriter{Writer: &buf}))
		require.True(t, json.Valid(buf.Bytes()), buf.String())
		var out struct {
			Scores map[string]map[string]any `json:"scores"`
		}
		require.NoError(t, json.Unmarshal(buf.Bytes(), &out))
		assert.Contains(t, out.Scores["//assets/asset1"], "//queries/check-a")
		assert.Contains(t, out.Scores["//assets/asset1"], "//queries/check-b")
		assert.NotContains(t, out.Scores["//assets/asset1"], "//queries/other-platform")
	})
}

// The Ubuntu fixture's bundle holds Linux, macOS and Windows data queries with
// identical code; only the Linux ones are resolved for the Ubuntu asset, so
// they are the ones reported.
func TestSharedCodeIsReportedUnderTheResolvedQuery(t *testing.T) {
	yr, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	report, err := ConvertToProto(yr)
	require.NoError(t, err)

	// Asserting inside the loop only: a report that carried no data at all
	// would run the body zero times and report success, which is the outcome
	// this test exists to catch.
	require.NotEmpty(t, report.Data, "the conversion produced no data section")

	for _, values := range report.Data {
		require.NotEmpty(t, values.Values)
		assert.Contains(t, values.Values, "//policy.api.mondoo.app/queries/mondoo-linux-installed-packages")
		assert.NotContains(t, values.Values, "//policy.api.mondoo.app/queries/mondoo-windows-packages")
		assert.Contains(t, values.Values, "//policy.api.mondoo.app/queries/mondoo-linux-mounts")
		assert.NotContains(t, values.Values, "//policy.api.mondoo.app/queries/mondoo-macos-mounts")
	}
}

// identicalChecksScan is a recorded scan of two failing checks with the same
// MQL: Check A (impact 80, scored) and Check B (impact 20, in preview). They
// share one code id, and one score keyed by it.
func identicalChecksScan(t *testing.T) *policy.ReportCollection {
	t.Helper()
	yr, err := reportfixture.IdenticalChecksScan()
	require.NoError(t, err)
	return yr
}

func TestIdenticalChecksAreAllReportedInEveryFormat(t *testing.T) {
	t.Run("sarif", func(t *testing.T) {
		report := toSarif(t, identicalChecksScan(t))
		require.Len(t, report.Runs, 1)
		run := report.Runs[0]

		require.NotNil(t, findRule(run, "check-a"))
		require.NotNil(t, findRule(run, "check-b"))

		risks := map[string]any{}
		for _, result := range run.Results {
			risks[*result.RuleID] = result.Properties["risk"]
		}
		assert.EqualValues(t, map[string]any{"check-a": 80.0, "check-b": 20.0}, risks)
		assert.EqualValues(t, 2, run.Properties["checksTotal"])
		// Check B is in preview, so its failure is excepted, not failed.
		assert.EqualValues(t, 1, run.Properties["checksFailed"])
		assert.EqualValues(t, 1, run.Properties["checksExcepted"])
	})

	t.Run("junit", func(t *testing.T) {
		buf := bytes.Buffer{}
		require.NoError(t, ConvertToJunit(identicalChecksScan(t), &iox.IOWriter{Writer: &buf}, false))
		var suites struct {
			Suites []struct {
				Cases []struct {
					Name string `xml:"name,attr"`
				} `xml:"testcase"`
			} `xml:"testsuite"`
		}
		require.NoError(t, xml.Unmarshal(buf.Bytes(), &suites), buf.String())
		var names []string
		for _, suite := range suites.Suites {
			for _, c := range suite.Cases {
				names = append(names, c.Name)
			}
		}
		assert.ElementsMatch(t, []string{"Check A", "Check B"}, names)
	})

	t.Run("csv", func(t *testing.T) {
		rows := rowsByCheck(t, renderCSV(t, identicalChecksScan(t)))
		require.Contains(t, rows, reportfixture.IdenticalCheckA)
		require.Contains(t, rows, reportfixture.IdenticalCheckB)
		assert.Equal(t, "80", rows[reportfixture.IdenticalCheckA][8])
		assert.Equal(t, "20", rows[reportfixture.IdenticalCheckB][8])
		assert.Len(t, rows, 2)
	})
}

// The preview of Check B takes its own result out of scoring, not the result
// of Check A, which shares the code id Check B ignores.
func TestIdenticalChecksPreviewExceptsOnlyItsOwnCheck(t *testing.T) {
	buf := bytes.Buffer{}
	rr := &defaultReporter{
		Reporter: &Reporter{
			Conf:          defaultPrintConfig(),
			Printer:       &printer.DefaultPrinter,
			Colors:        &colors.DefaultColorTheme,
			RiskThreshold: DEFAULT_RISK_THRESHOLD,
		},
		output: &iox.IOWriter{Writer: &buf},
		data:   identicalChecksScan(t),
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
		if strings.HasSuffix(line, "Check A") || strings.HasSuffix(line, "Check B") {
			sections[section] = append(sections[section], line[len(line)-len("Check A"):])
		}
	}
	assert.Equal(t, map[string][]string{
		"Failing":    {"Check A"},
		"Exceptions": {"Check B"},
	}, sections, buf.String())
}

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*m`)
