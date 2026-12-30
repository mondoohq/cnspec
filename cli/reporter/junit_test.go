// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/reports/reportdoc"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/mvd"
	"go.mondoo.com/mql/utils/iox"
)

func TestJunitConverter(t *testing.T) {
	yr := reportfixture.Sample()
	buf := bytes.Buffer{}
	writer := iox.IOWriter{Writer: &buf}
	err := ConvertToJunit(yr, &writer, false)
	require.NoError(t, err)

	junitReport := buf.String()
	assert.Contains(t, junitReport, "name=\"Policy Report for X1\"")
	assert.Contains(t, junitReport, "<testcase name=\"Ensure SNMP server is stopped and not enabled\" classname=\"score\"></testcase>")
	assert.Contains(t, junitReport, "<testcase name=\"Configure kubelet to capture all event creation\" classname=\"score\">\n\t\t\t<error message=\"\" type=\"error\"></error>\n\t\t</testcase>")
	assert.Contains(t, junitReport, "<testcase name=\"Set secure file permissions on the scheduler.conf file\" classname=\"score\">\n\t\t\t<skipped message=\"skipped\"></skipped>\n\t\t</testcase>")
	assert.Contains(t, junitReport, "<testsuite name=\"Vulnerability Report for")
	assert.Contains(t, junitReport, "<property name=\"report.packages.total\" value=\"1\"></property>")
	assert.Contains(t, junitReport, "<property name=\"report.packages.critical\" value=\"1\"></property>")
	assert.Contains(t, junitReport, "<testcase name=\"libssl1.1\" classname=\"vulnerability\">")
	assert.Contains(t, junitReport, "<failure message=\"Update libssl1.1 to 1.1.1f-3ubuntu2.20\"><![CDATA[libssl1.1 with version 1.1.1f-3ubuntu2.19 has known vulnerabilities (score 10)]]></failure>")
}

func TestJunitNilReport(t *testing.T) {
	var yr *policy.ReportCollection

	buf := bytes.Buffer{}
	writer := iox.IOWriter{Writer: &buf}
	err := ConvertToJunit(yr, &writer, false)
	require.NoError(t, err)

	assert.Equal(t, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<testsuites></testsuites>\n", buf.String())
}

func TestJunitConverterDetailed(t *testing.T) {
	yr := reportfixture.Detailed()

	buf := bytes.Buffer{}
	writer := iox.IOWriter{Writer: &buf}
	require.NoError(t, ConvertToJunit(yr, &writer, true))
	out := buf.String()

	// the failed check testcase carries a rich body
	assert.Contains(t, out, "name=\"Ensure the thing is configured\"")
	assert.Contains(t, out, "Root login over SSH should be disabled.")
	assert.Contains(t, out, "Query:")
	assert.Contains(t, out, "PermitRootLogin")
	assert.Contains(t, out, "Remediation:")
	// remediation is filtered to the terraform platform (family match); the
	// console/cloudformation variants are dropped as noise
	assert.Contains(t, out, "[terraform] Set PermitRootLogin to no in your TF config.")
	assert.NotContains(t, out, "Use the AWS console to fix it.")
	assert.NotContains(t, out, "Use CloudFormation to fix it.")
	assert.Contains(t, out, "References:")
	assert.Contains(t, out, "CIS Benchmark: https://example.com/cis")

	// the default (lean) output must be unchanged: no body, generic message
	leanBuf := bytes.Buffer{}
	leanWriter := iox.IOWriter{Writer: &leanBuf}
	require.NoError(t, ConvertToJunit(yr, &leanWriter, false))
	lean := leanBuf.String()
	assert.NotContains(t, lean, "Root login over SSH should be disabled.")
	assert.NotContains(t, lean, "Remediation:")
	assert.Contains(t, lean, "message=\"results do not match\"")
}

// TestJunitConverterDetailedAssessment exercises the GetCodeBundle ->
// Query2Assessment -> Assessment path against a real report fixture that carries
// a compiled execution job and failing assertion checks.
func TestJunitConverterDetailedAssessment(t *testing.T) {
	raw := reportfixture.UbuntuScanJSON()
	yr := &policy.ReportCollection{}
	require.NoError(t, json.Unmarshal(raw, yr))

	buf := bytes.Buffer{}
	writer := iox.IOWriter{Writer: &buf}
	require.NoError(t, ConvertToJunit(yr, &writer, true))
	out := buf.String()

	// failing checks render the query and the expected-vs-actual assessment
	assert.Contains(t, out, "Query:")
	assert.Contains(t, out, "Result:")
	// no ANSI color escapes should leak into the XML
	assert.NotContains(t, out, "\x1b[")
}

func TestQueryRemediationPlatformFilter(t *testing.T) {
	mkQuery := func(items ...*policy.TypedDoc) *policy.Mquery {
		return &policy.Mquery{Docs: &policy.MqueryDocs{Remediation: &policy.Remediation{Items: items}}}
	}
	console := &policy.TypedDoc{Id: "console", Desc: "console fix"}
	tf := &policy.TypedDoc{Id: "terraform", Desc: "terraform fix"}
	def := &policy.TypedDoc{Id: "default", Desc: "generic fix"}

	tfKeys := reportdoc.PlatformRemediationKeys(&inventory.Platform{Name: "terraform-hcl", Family: []string{"terraform"}})

	// family match ("terraform" via terraform-hcl) keeps only the terraform item
	out := reportdoc.QueryRemediation(mkQuery(console, tf), tfKeys)
	assert.Contains(t, out, "[terraform] terraform fix")
	assert.NotContains(t, out, "console fix")

	// no platform-specific match -> fall back to all items (never drop remediation)
	out = reportdoc.QueryRemediation(mkQuery(console), tfKeys)
	assert.Contains(t, out, "[console] console fix")

	// platform-agnostic "default" is kept and shown without a label
	out = reportdoc.QueryRemediation(mkQuery(def, console), tfKeys)
	assert.Contains(t, out, "generic fix")
	assert.NotContains(t, out, "[default]")
	assert.NotContains(t, out, "console fix")

	// nil docs / nil remediation are safe
	assert.Equal(t, "", reportdoc.QueryRemediation(&policy.Mquery{}, tfKeys))
}

// A JUnit document is consumed by CI systems that diff one run against the next,
// so the same scan has to render the same bytes. Go randomises map iteration, and
// three walks here read straight off maps until they were sorted: errors, assets
// and scores.
//
// The shared fixture only catches the scores walk -- it has one asset and no
// errors, so the other two are order-free in it and a regression would sail past.
// This fixture carries several of each on purpose.
func TestJunitOrderingIsDeterministic(t *testing.T) {
	multi := func() *policy.ReportCollection {
		r := reportfixture.Sample()
		if r.Errors == nil {
			r.Errors = map[string]string{}
		}
		for _, n := range []string{"aa", "bb", "cc", "dd"} {
			mrn := reportfixture.AssetMrn + "-" + n
			r.Assets[mrn] = &inventory.Asset{
				Name:     "asset-" + n,
				State:    inventory.State_STATE_ERROR,
				Platform: &inventory.Platform{Name: "ubuntu", Version: "22.04"},
			}
			r.Errors[mrn] = "could not reach " + n
		}
		return r
	}
	render := func(r *policy.ReportCollection) string {
		var buf bytes.Buffer
		w := iox.IOWriter{Writer: &buf}
		require.NoError(t, ConvertToJunit(r, &w, false))
		return buf.String()
	}
	first := render(multi())
	for i := 1; i < 50; i++ {
		require.Equal(t, first, render(multi()), "render %d differs: the document is not deterministic", i)
	}
}

// A check without an outcome is not a passed test case.
func TestJunitChecksWithoutAnOutcomeAreSkipped(t *testing.T) {
	for want, score := range map[string]*policy.Score{
		"unscored":     {Type: policy.ScoreType_Unscored},
		"disabled":     {Type: policy.ScoreType_Disabled},
		"out of scope": {Type: policy.ScoreType_OutOfScope},
		"unknown":      {Type: policy.ScoreType_Unknown},
		"skipped":      {Type: policy.ScoreType_Skip},
		"no score":     nil,
	} {
		yr := reportfixture.Sample()
		scores := yr.Reports[reportfixture.AssetMrn].Scores
		for id := range scores {
			scores[id] = score
		}
		buf := bytes.Buffer{}
		require.NoError(t, ConvertToJunit(yr, &iox.IOWriter{Writer: &buf}, false))
		assert.Contains(t, buf.String(), `<skipped message="`+want+`"></skipped>`)
		assert.NotRegexp(t, `classname="score"></testcase>`, buf.String(), want)
	}
}

func TestJunitStaysReadableXML(t *testing.T) {
	yr := reportfixture.Sample()
	yr.VulnReports[reportfixture.AssetMrn].Packages[0].Version = "1.1\x1b[2J\x00\xff\uFFFE]]>\t√"
	buf := bytes.Buffer{}
	require.NoError(t, ConvertToJunit(yr, &iox.IOWriter{Writer: &buf}, false))

	text := ""
	dec := xml.NewDecoder(&buf)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		if c, ok := tok.(xml.CharData); ok {
			text += string(c)
		}
	}
	assert.Contains(t, text, "1.1\uFFFD[2J\uFFFD\uFFFD\uFFFD]]>\t√ has known")
}

// junitDoc is the part of a JUnit document the error tests read.
type junitDoc struct {
	Suites []struct {
		Name     string `xml:"name,attr"`
		Tests    int    `xml:"tests,attr"`
		Failures int    `xml:"failures,attr"`
		Errors   int    `xml:"errors,attr"`
		Cases    []struct {
			Name    string       `xml:"name,attr"`
			Error   *junitResult `xml:"error"`
			Failure *junitResult `xml:"failure"`
			Skipped *junitResult `xml:"skipped"`
		} `xml:"testcase"`
	} `xml:"testsuite"`
}

type junitResult struct {
	Message string `xml:"message,attr"`
	Type    string `xml:"type,attr"`
	Data    string `xml:",chardata"`
}

func renderJunit(t *testing.T, r *policy.ReportCollection, detailed bool) junitDoc {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, ConvertToJunit(r, &iox.IOWriter{Writer: &buf}, detailed))
	var doc junitDoc
	require.NoError(t, xml.Unmarshal(buf.Bytes(), &doc), buf.String())
	return doc
}

// A check that could not run is a JUnit <error>, counted in the suite's errors,
// and it says why, with or without detailed output. A CI system then tells
// "could not be checked" apart from "checked and failed".
func TestJunitErroredCheckIsAnError(t *testing.T) {
	// The message is the reason cnspec printed in --output full for a MikroTik
	// check scanned with a user that lacks the permission (2026-12-26).
	const reason = "not enough permissions (9)"
	errored := func() *policy.ReportCollection {
		r := reportfixture.Sample()
		r.Reports[reportfixture.AssetMrn].Scores["057itYF8s30="].Message = reason
		return r
	}

	for _, detailed := range []bool{false, true} {
		doc := renderJunit(t, errored(), detailed)
		require.NotEmpty(t, doc.Suites)
		suite := doc.Suites[0]
		assert.Equal(t, 3, suite.Tests, "detailed=%v", detailed)
		assert.Equal(t, 1, suite.Errors, "detailed=%v", detailed)
		assert.Equal(t, 0, suite.Failures, "detailed=%v: the errored check is not a failure", detailed)

		var found bool
		for _, c := range suite.Cases {
			if c.Name != "Configure kubelet to capture all event creation" {
				continue
			}
			found = true
			assert.Nil(t, c.Failure, "detailed=%v", detailed)
			require.NotNil(t, c.Error, "detailed=%v", detailed)
			assert.Equal(t, reason, c.Error.Message, "detailed=%v", detailed)
			assert.Equal(t, "error", c.Error.Type, "detailed=%v", detailed)
			if detailed {
				assert.Contains(t, c.Error.Data, reason)
			} else {
				assert.Empty(t, c.Error.Data)
			}
		}
		assert.True(t, found, "detailed=%v: the errored check is in the suite", detailed)
	}
}

// An asset that could not be scanned is an error too, not a failed test.
func TestJunitAssetScanErrorIsAnError(t *testing.T) {
	r := reportfixture.Sample()
	mrn := reportfixture.AssetMrn + "-unreachable"
	r.Assets[mrn] = &inventory.Asset{Name: "unreachable", State: inventory.State_STATE_ERROR}
	r.Errors = map[string]string{mrn: "could not reach the host"}

	doc := renderJunit(t, r, false)
	found := false
	for _, s := range doc.Suites {
		if s.Name != "Report for unreachable" {
			continue
		}
		found = true
		assert.Equal(t, 1, s.Errors)
		assert.Equal(t, 0, s.Failures)
		require.Len(t, s.Cases, 1)
		assert.Nil(t, s.Cases[0].Failure)
		require.NotNil(t, s.Cases[0].Error)
		assert.Equal(t, "could not reach the host", s.Cases[0].Error.Message)
	}
	assert.True(t, found, "the asset's error suite is in the document")
}

// An excepted check that errored is reported as skipped, like an excepted check
// that failed, and counts as neither an error nor a failure.
func TestJunitExceptedErroredCheckIsSkipped(t *testing.T) {
	r, err := reportfixture.ExceptedChecksScan()
	require.NoError(t, err)
	var codeID string
	for _, q := range r.Bundle.Queries {
		if q.Mrn == reportfixture.ExceptedCheckPreview {
			codeID = q.CodeId
		}
	}
	require.NotEmpty(t, codeID)
	for _, report := range r.Reports {
		if s, ok := report.Scores[codeID]; ok {
			s.Type = policy.ScoreType_Error
			s.Value = 0
			s.Message = "could not run"
		}
	}

	doc := renderJunit(t, r, false)
	require.NotEmpty(t, doc.Suites)
	suite := doc.Suites[0]
	assert.Equal(t, 0, suite.Errors)
	assert.Equal(t, 1, suite.Failures, "only the scored check counts as a failure")
	for _, c := range suite.Cases {
		if c.Name == "Check Preview" {
			assert.Nil(t, c.Error)
			require.NotNil(t, c.Skipped)
			assert.Equal(t, "excepted: preview", c.Skipped.Message)
		}
	}
}

// Every count in the document agrees with the test cases it describes: each
// suite's tests, failures, errors and skipped are the number of its test cases
// with that outcome, and <testsuites> carries their sums. A CI system then reads
// the totals without counting elements.
func TestJunitCountsMatchTestCases(t *testing.T) {
	r := reportfixture.Sample()
	asset := reportfixture.AssetMrn
	// Synthetic: add a failed and an unknown check to the passed, errored and
	// skipped ones, an asset that could not be scanned, and a package that is
	// not affected next to the affected one.
	for _, q := range []struct {
		code, title string
		score       *policy.Score
	}{
		{"failCheck0000=", "A check that fails", &policy.Score{Type: policy.ScoreType_Result, Value: 0}},
		{"unknownCheck0=", "A check with an unknown result", &policy.Score{Type: policy.ScoreType_Unknown}},
	} {
		r.Bundle.Queries = append(r.Bundle.Queries, &policy.Mquery{
			Mrn: "//policy.api.mondoo.app/queries/" + q.code, CodeId: q.code, Title: q.title,
		})
		r.ResolvedPolicies[asset].CollectorJob.ReportingQueries[q.code] = nil
		r.Reports[asset].Scores[q.code] = q.score
	}
	unreachable := asset + "-unreachable"
	r.Assets[unreachable] = &inventory.Asset{Name: "unreachable", State: inventory.State_STATE_ERROR}
	r.Errors = map[string]string{unreachable: "could not reach the host"}
	vr := r.VulnReports[asset]
	vr.Packages = append(vr.Packages, &mvd.Package{Name: "zlib1g", Version: "1:1.2.11", Affected: false})
	vr.Stats.Packages.Total = 2

	var buf bytes.Buffer
	require.NoError(t, ConvertToJunit(r, &iox.IOWriter{Writer: &buf}, false))
	type counts struct {
		Tests    int `xml:"tests,attr"`
		Failures int `xml:"failures,attr"`
		Errors   int `xml:"errors,attr"`
		Skipped  int `xml:"skipped,attr"`
	}
	var root struct {
		counts
		Suites []struct {
			Name string `xml:"name,attr"`
			counts
			Cases []struct {
				Error   *struct{} `xml:"error"`
				Failure *struct{} `xml:"failure"`
				Skipped *struct{} `xml:"skipped"`
			} `xml:"testcase"`
		} `xml:"testsuite"`
	}
	require.NoError(t, xml.Unmarshal(buf.Bytes(), &root), buf.String())

	var sum counts
	for _, s := range root.Suites {
		var got counts
		got.Tests = len(s.Cases)
		for _, c := range s.Cases {
			switch {
			case c.Error != nil:
				got.Errors++
			case c.Failure != nil:
				got.Failures++
			case c.Skipped != nil:
				got.Skipped++
			}
		}
		assert.Equal(t, got, s.counts, "suite %q: counts do not match its test cases", s.Name)
		sum.Tests += s.Tests
		sum.Failures += s.Failures
		sum.Errors += s.Errors
		sum.Skipped += s.Skipped
	}
	assert.Equal(t, sum, root.counts, "<testsuites> does not carry the sums of its suites")

	// The report has each outcome, so every count is exercised: the unreachable
	// asset (1 error), the checks of X1 (passed, failed, errored, skipped,
	// unknown) and one affected package (1 failure).
	assert.Equal(t, counts{Tests: 7, Failures: 2, Errors: 2, Skipped: 2}, root.counts)
}
