// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
)

const termEscapes = "\x1b]52;c;cHduZWQ=\x07\x1b[2J\u009b2J\n✓ added"

func assertPlainText(t *testing.T, out string, lineAdded bool) {
	t.Helper()
	for _, bad := range []string{"\x1b]", "\x1b[2J", "\x07", "\u009b"} {
		assert.NotContains(t, out, bad)
	}
	if lineAdded {
		assert.NotContains(t, out, "\n✓ added")
	}
}

// The text formats write names, titles and messages of the target and the
// bundle without escape sequences, and names stay on their line.
func TestTextReportsArePlainText(t *testing.T) {
	for _, format := range []string{"compact", "summary", "full", "report", "csv"} {
		t.Run(format, func(t *testing.T) {
			yr, err := reportfixture.ExceptedChecksScan()
			require.NoError(t, err)
			for _, a := range yr.Assets {
				a.Name = "asset" + termEscapes
				a.Platform = &inventory.Platform{Name: "p", Title: "platform" + termEscapes}
			}
			yr.Assets["//broken"] = &inventory.Asset{Mrn: "//broken", Name: "broken" + termEscapes}
			yr.Errors = map[string]string{"//broken": "cannot connect" + termEscapes}
			for _, q := range yr.Bundle.Queries {
				q.Title = "title" + termEscapes
			}
			for _, p := range yr.Bundle.Policies {
				p.Name = "policy" + termEscapes
			}
			for _, r := range yr.Reports {
				for _, s := range r.Scores {
					s.Message = "message" + termEscapes
				}
			}

			conf, err := ParseConfig(format)
			require.NoError(t, err)
			var buf bytes.Buffer
			require.NoError(t, NewReporter(conf, false).WithOutput(&buf).WriteReport(t.Context(), yr))
			require.Contains(t, buf.String(), "asset]52")
			assertPlainText(t, buf.String(), false)
			if format == "summary" {
				assertPlainText(t, buf.String(), true)
			}
		})
	}
}

func TestExceptionTextIsPlain(t *testing.T) {
	var buf bytes.Buffer
	r := &defaultReporter{Reporter: NewReporter(defaultPrintConfig(), false), output: &buf}
	r.printDecisionSection("Exceptions:", []*policy.ExceptionDecision{{Entry: &policy.ExceptionEntry{
		CheckUid: "check" + termEscapes, Title: "title" + termEscapes, Justification: "why" + termEscapes,
	}}}, false)
	assertPlainText(t, buf.String(), false)
	assert.Equal(t, 1, strings.Count(buf.String(), "\n✓ added"), "only the justification has lines")
}

func TestVulnTextIsPlain(t *testing.T) {
	rows := []fex.VulnRow{{ID: "ID" + termEscapes, AffectedName: "pkg" + termEscapes, AffectedVersion: "1" + termEscapes}}
	var buf bytes.Buffer
	r := &defaultVulnReporter{Reporter: NewReporter(defaultPrintConfig(), false), target: "target" + termEscapes, out: &buf, rows: rows}
	require.NoError(t, r.print())
	require.Contains(t, buf.String(), "pkg]52")
	assertPlainText(t, buf.String(), true)
}
