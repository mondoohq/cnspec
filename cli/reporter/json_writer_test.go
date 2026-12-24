// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/reportfixture"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
)

const c1Text = "web\u009b2J\u007f \u0080\u009f\u00a0Größe 網"

func assertNoTerminalControls(t *testing.T, out []byte) {
	t.Helper()
	for _, r := range string(out) {
		assert.False(t, r >= 0x7f && r < 0xa0, "%U is in the output", r)
	}
}

func TestJsonWriter(t *testing.T) {
	raw, err := json.Marshal(c1Text)
	require.NoError(t, err)

	// The bytes of one character can arrive in two writes.
	for size := 1; size <= len(raw); size++ {
		var buf bytes.Buffer
		w := &jsonWriter{out: &buf}
		for p := raw; len(p) > 0; {
			n, err := w.Write(p[:min(size, len(p))])
			require.NoError(t, err)
			p = p[n:]
		}
		assertNoTerminalControls(t, buf.Bytes())
		var got string
		require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
		assert.Equal(t, c1Text, got, "in writes of %d bytes", size)
	}
}

func TestJsonFormatsEscapeTerminalControls(t *testing.T) {
	for _, format := range []string{"json-v1", "json-v2", "json-full", "sarif", "hdf", "ocsf-json"} {
		t.Run(format, func(t *testing.T) {
			yr, err := reportfixture.UbuntuScan()
			require.NoError(t, err)
			for _, asset := range yr.Assets {
				asset.Name = c1Text
			}
			conf, err := ParseConfig(format)
			require.NoError(t, err)
			var buf bytes.Buffer
			require.NoError(t, NewReporter(conf, false).WithOutput(&buf).WriteReport(context.Background(), yr))
			assertNoTerminalControls(t, buf.Bytes())
			assert.Contains(t, buf.String(), `web\u009b2J\u007f`)
		})
	}
	for _, format := range []string{"json", "sarif", "ocsf-json"} {
		t.Run("vuln "+format, func(t *testing.T) {
			conf, err := ParseConfig(format)
			require.NoError(t, err)
			conf.printVulnerabilities = true
			var buf bytes.Buffer
			vex := []*fex.VulnerabilityExchange{{Id: "CVE-1", Summary: c1Text}}
			require.NoError(t, NewReporter(conf, false).WithOutput(&buf).PrintVulns(vex, c1Text))
			assertNoTerminalControls(t, buf.Bytes())
			assert.Contains(t, buf.String(), `web\u009b2J\u007f`)
		})
	}
}

func TestJsonOutputEncodesErrors(t *testing.T) {
	text := "line one\nline\ttwo \"quoted\" \x1b[31m <b> \\ \u200b"
	raw, err := reportToJsonV1(&policy.ReportCollection{Errors: map[string]string{"asset\x01": text}})
	require.NoError(t, err)

	var doc struct {
		Errors map[string]string `json:"errors"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	assert.Equal(t, map[string]string{"asset\x01": text}, doc.Errors)
	assert.Contains(t, string(raw), "<b>")
}
