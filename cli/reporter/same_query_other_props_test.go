// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/datalakes/inmemory"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/executor"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/cli/printer"
	"go.mondoo.com/mql/cli/theme/colors"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
	"go.mondoo.com/mql/utils/iox"
)

// The two checks and the two data queries have the same MQL and other property
// values. They share a code id in the bundle and run under two ids, so a report
// has to look up each of them by the id it ran with.
const sameQueryOtherProps = `
owner_mrn: //test.sth
policies:
- uid: limits
  name: Limits
  version: 1.0.0
  groups:
  - filters: "true"
    checks:
    - uid: loose
    - uid: strict
    queries:
    - uid: limit-ten
    - uid: limit-four
queries:
- uid: loose
  title: Check loose
  impact: 80
  mql: 5 <= props.limit
  props: [{uid: limit, mql: return 10}]
- uid: strict
  title: Check strict
  impact: 80
  mql: 5 <= props.limit
  props: [{uid: limit, mql: return 4}]
- uid: limit-ten
  title: Ten
  mql: props.limit + 1
  props: [{uid: limit, mql: return 10}]
- uid: limit-four
  title: Four
  mql: props.limit + 1
  props: [{uid: limit, mql: return 4}]
`

func sameQueryOtherPropsScan(t *testing.T) *policy.ReportCollection {
	t.Helper()
	const asset = "//assets/asset1"
	ctx := t.Context()
	runtime := testutils.LinuxMock()
	_, srv, err := inmemory.NewServices(runtime)
	require.NoError(t, err)
	bundle, err := policy.BundleFromYAML([]byte(sameQueryOtherProps))
	require.NoError(t, err)
	_, err = srv.SetBundle(ctx, bundle)
	require.NoError(t, err)
	_, err = srv.Assign(ctx, &policy.PolicyAssignment{AssetMrn: asset, PolicyMrns: []string{"//test.sth/policies/limits"}})
	require.NoError(t, err)
	rp, err := srv.ResolveAndUpdateJobs(ctx, &policy.UpdateAssetJobsReq{AssetMrn: asset, AssetFilters: []*policy.Mquery{{Mql: "true"}}})
	require.NoError(t, err)
	require.NoError(t, executor.ExecuteResolvedPolicy(ctx, runtime, srv, asset, rp, mql.DefaultFeatures, nil))
	_, err = policy.WaitUntilDone(srv, asset, asset, 5*time.Second)
	require.NoError(t, err)
	report, err := srv.GetReport(ctx, &policy.EntityScoreReq{EntityMrn: asset, ScoreMrn: asset})
	require.NoError(t, err)
	return &policy.ReportCollection{
		Assets:           map[string]*inventory.Asset{asset: {Mrn: asset, Name: "asset1"}},
		Bundle:           bundle,
		ResolvedPolicies: map[string]*policy.ResolvedPolicy{asset: rp},
		Reports:          map[string]*policy.Report{asset: report},
	}
}

func TestSameQueryWithOtherPropsInEveryFormat(t *testing.T) {
	const (
		loose  = "//test.sth/queries/loose"
		strict = "//test.sth/queries/strict"
		ten    = "//test.sth/queries/limit-ten"
		four   = "//test.sth/queries/limit-four"
	)
	scan := sameQueryOtherPropsScan(t)

	t.Run("json", func(t *testing.T) {
		buf := bytes.Buffer{}
		require.NoError(t, ConvertToJSON(scan, &iox.IOWriter{Writer: &buf}))
		var out struct {
			Data   map[string]map[string]any `json:"data"`
			Scores map[string]map[string]struct {
				Status string `json:"status"`
			} `json:"scores"`
		}
		require.NoError(t, json.Unmarshal(buf.Bytes(), &out), buf.String())
		scores, data := out.Scores["//assets/asset1"], out.Data["//assets/asset1"]
		assert.Equal(t, "pass", scores[loose].Status)
		assert.Equal(t, "fail", scores[strict].Status)
		assert.Contains(t, mustJSON(t, data[ten]), "11")
		assert.Contains(t, mustJSON(t, data[four]), "5")
		assert.Len(t, data, 2)
	})

	t.Run("proto", func(t *testing.T) {
		report, err := ConvertToProto(scan)
		require.NoError(t, err)
		scores, data := report.Scores["//assets/asset1"].Values, report.Data["//assets/asset1"].Values
		assert.Equal(t, "pass", scores[loose].GetStatus())
		assert.Equal(t, "fail", scores[strict].GetStatus())
		assert.Contains(t, data, ten)
		assert.Contains(t, data, four)
	})

	t.Run("csv", func(t *testing.T) {
		rows := rowsByCheck(t, renderCSV(t, scan))
		require.Len(t, rows, 2)
		assert.Contains(t, rows[loose], "pass")
		assert.Contains(t, rows[strict], "fail")
	})

	t.Run("sarif", func(t *testing.T) {
		run := toSarif(t, scan).Runs[0]
		assert.EqualValues(t, 2, run.Properties["checksTotal"])
		assert.EqualValues(t, 1, run.Properties["checksFailed"])
	})

	t.Run("junit", func(t *testing.T) {
		buf := bytes.Buffer{}
		require.NoError(t, ConvertToJunit(scan, &iox.IOWriter{Writer: &buf}, false))
		assert.Contains(t, buf.String(), `tests="2" failures="1"`)
	})

	t.Run("full", func(t *testing.T) {
		buf := bytes.Buffer{}
		conf := defaultPrintConfig()
		conf.isCompact = false
		rr := &defaultReporter{
			Reporter: &Reporter{Conf: conf, Printer: &printer.DefaultPrinter, Colors: &colors.DefaultColorTheme, RiskThreshold: DEFAULT_RISK_THRESHOLD},
			output:   &iox.IOWriter{Writer: &buf},
			data:     scan,
		}
		require.NoError(t, rr.print())
		text := ansiEscape.ReplaceAllString(buf.String(), "")
		failing, passing := strings.Index(text, "Failing:"), strings.Index(text, "Passing:")
		require.NotEqual(t, -1, failing, text)
		require.NotEqual(t, -1, passing, text)
		assert.Contains(t, text, "Check loose")
		assert.Contains(t, text, "Check strict")
	})
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	res, err := json.Marshal(v)
	require.NoError(t, err)
	return string(res)
}
