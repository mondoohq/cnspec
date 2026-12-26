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
	assert.Contains(t, junitReport, "<testcase name=\"Configure kubelet to capture all event creation\" classname=\"score\">\n\t\t\t<failure message=\"\" type=\"error\"></failure>\n\t\t</testcase>")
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
