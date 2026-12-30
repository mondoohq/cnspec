// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// callResults calls the tool for an action, as the results tool had them:
// get is query_details, show is show, the rest findings.
func callResults(t *testing.T, host *fakeHost, args string) (string, error) {
	t.Helper()
	var a struct{ Action string }
	require.NoError(t, json.Unmarshal([]byte(args), &a))
	tool := findingsTool(host)
	switch a.Action {
	case "get":
		tool = queryDetailsTool(host)
	case "show":
		tool = showTool(host)
	}
	return tool.Call(context.Background(), json.RawMessage(args))
}

type listed struct {
	Total      int
	Offset     int
	NextOffset *int `json:"next_offset"`
	Checks     []struct{ ID, Title, Severity, Status, Asset string }
}

func listChecks(t *testing.T, host *fakeHost, args string) listed {
	t.Helper()
	out, err := callResults(t, host, args)
	require.NoError(t, err, out)
	var l listed
	require.NoError(t, json.Unmarshal([]byte(out), &l), out)
	return l
}

func TestResultsNone(t *testing.T) {
	host := &fakeHost{}
	_, err := callResults(t, host, `{"action":"summary"}`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no results yet; no scan was started")
	host.scanning = true
	_, err = callResults(t, host, `{"action":"list"}`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no results yet; a scan is running")
	_, err = callResults(t, host, `{"action":"show","check":"x"}`)
	require.Error(t, err)
	assert.Empty(t, host.views)
}

func TestResultsSummary(t *testing.T) {
	host := &fakeHost{report: mustReport(t)}
	out, err := callResults(t, host, `{"action":"summary"}`)
	require.NoError(t, err)
	var s struct {
		Assets []struct {
			Asset  string
			Score  *int
			Failed map[string]int `json:"failed_by_severity"`
			Passed map[string]int `json:"passed_by_severity"`
		}
	}
	require.NoError(t, json.Unmarshal([]byte(out), &s), out)
	require.Len(t, s.Assets, 1)
	assert.Equal(t, "ubuntu:24.04", s.Assets[0].Asset)
	assert.NotNil(t, s.Assets[0].Score)
	assert.NotEmpty(t, s.Assets[0].Failed)
	assert.NotEmpty(t, s.Assets[0].Passed)

	_, err = callResults(t, host, `{"action":"summary","asset":"nothing-like-it"}`)
	assert.ErrorContains(t, err, "no asset matches")
	_, err = callResults(t, host, `{"action":"nope"}`)
	assert.ErrorContains(t, err, "action must be")
}

func TestResultsList(t *testing.T) {
	host := &fakeHost{report: mustReport(t)}
	all := listChecks(t, host, `{"action":"list","limit":100}`)
	require.Greater(t, all.Total, 10)
	assert.Equal(t, "failed", all.Checks[0].Status, "worst first")

	page := listChecks(t, host, `{"action":"list","limit":5}`)
	assert.Len(t, page.Checks, 5)
	require.NotNil(t, page.NextOffset)
	next := listChecks(t, host, `{"action":"list","limit":5,"offset":5}`)
	assert.Equal(t, all.Checks[5].ID, next.Checks[0].ID, "pages follow on")
	assert.Len(t, listChecks(t, host, `{"action":"list"}`).Checks, min(all.Total, 25), "25 by default")

	failed := listChecks(t, host, `{"action":"list","status":"failed","limit":100}`)
	require.Positive(t, failed.Total)
	for _, c := range failed.Checks {
		assert.Equal(t, "failed", c.Status)
	}
	passed := listChecks(t, host, `{"action":"list","status":"passed","limit":100}`)
	for _, c := range passed.Checks {
		assert.Equal(t, "passed", c.Status)
	}
	assert.LessOrEqual(t, failed.Total+passed.Total, all.Total)

	for _, sev := range Severities {
		got := listChecks(t, host, `{"action":"list","severity":"`+sev+`","limit":100}`)
		n := 0
		for _, c := range all.Checks {
			if SeverityRank(c.Severity) >= SeverityRank(sev) {
				n++
			}
		}
		assert.Equal(t, n, got.Total, sev)
		for _, c := range got.Checks {
			assert.GreaterOrEqual(t, SeverityRank(c.Severity), SeverityRank(sev), c.Title)
		}
	}

	word := listChecks(t, host, `{"action":"list","query":"ssh","limit":100}`)
	require.Positive(t, word.Total)
	for _, c := range word.Checks {
		assert.Contains(t, c.Title+" "+c.ID, "ssh")
	}
	assert.Zero(t, listChecks(t, host, `{"action":"list","policy":"no such policy"}`).Total)

	_, err := callResults(t, host, `{"action":"list","severity":"huge"}`)
	assert.ErrorContains(t, err, "severity must be")
	_, err = callResults(t, host, `{"action":"list","status":"maybe"}`)
	assert.ErrorContains(t, err, "status must be")
}

func TestResultsGet(t *testing.T) {
	host := &fakeHost{report: mustReport(t)}
	worst := listChecks(t, host, `{"action":"list","limit":1}`).Checks[0]
	out, err := callResults(t, host, `{"action":"get","check":"`+worst.ID+`"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "id: "+worst.ID)
	assert.Contains(t, out, "Check: "+worst.Title)
	assert.Contains(t, out, "Result: FAIL")
	assert.Contains(t, out, "Remediation:")
	assert.Contains(t, out, "MQL query:")

	// the same details the finding chat sends
	var c CheckData
	for _, a := range Assets(host.report) {
		for _, ch := range a.Checks {
			if ch.ID() == worst.ID {
				c = ch
			}
		}
	}
	assert.Contains(t, FindingPrompt(c.Finding(), ""), c.Finding().Details())
	assert.Contains(t, out, c.Finding().Details())

	byTitle, err := callResults(t, host, `{"action":"get","check":"`+worst.Title+`"}`)
	require.NoError(t, err)
	assert.Equal(t, out, byTitle)
	_, err = callResults(t, host, `{"action":"get"}`)
	assert.ErrorContains(t, err, "check is required")
	_, err = callResults(t, host, `{"action":"get","check":"no such check anywhere"}`)
	assert.ErrorContains(t, err, "no check matches")
}

func TestResultsShow(t *testing.T) {
	host := &fakeHost{report: mustReport(t)}
	worst := listChecks(t, host, `{"action":"list","limit":1}`).Checks[0]
	// no reason: refused, so the agent retries with one; nothing is shown
	_, err := callResults(t, host, `{"action":"show","check":"`+worst.ID+`"}`)
	assert.ErrorContains(t, err, "give a reason")
	assert.Empty(t, host.views)
	_, err = callResults(t, host, `{"action":"show","check":"`+worst.ID+`","reason":"   "}`)
	assert.ErrorContains(t, err, "give a reason")

	out, err := callResults(t, host, `{"action":"show","check":"`+worst.ID+`","reason":"Anyone can read it."}`)
	require.NoError(t, err)
	assert.Contains(t, out, "cnspec shows the user")
	require.Len(t, host.views, 1)
	v := host.views[0]
	assert.Equal(t, "Anyone can read it.", v.Reason)
	assert.NotEmpty(t, v.AssetMrn)
	assert.Contains(t, v.CheckMrn, worst.ID)

	// a filter
	_, err = callResults(t, host, `{"action":"show","status":"failed","severity":"high","query":"ssh","reason":"r"}`)
	require.NoError(t, err)
	assert.Equal(t, View{Status: "failed", Severity: "high", Text: "ssh", Reason: "r"}, host.views[1])
	// a check the filter hides is refused
	_, err = callResults(t, host, `{"action":"show","check":"`+worst.ID+`","status":"passed","reason":"r"}`)
	assert.ErrorContains(t, err, "the filter hides")
	assert.Len(t, host.views, 2)

	// the host refuses while the user is in the scan form
	host.showErr = errors.New("no results yet")
	_, err = callResults(t, host, `{"action":"show","check":"`+worst.ID+`","reason":"r"}`)
	assert.ErrorContains(t, err, "no results yet")
}

func TestOutputOffsetOutOfRange(t *testing.T) {
	scans := []Scan{{ID: 1, Mode: "sbom", Output: "NAME VERSION"}}
	out, err := output(scans, 0, -1)
	require.NoError(t, err)
	assert.Contains(t, out, "NAME VERSION")
	out, err = output(scans, 0, 1000)
	require.NoError(t, err)
	assert.NotContains(t, out, "NAME VERSION")
}
