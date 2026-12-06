// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"os"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/reporter"
	"go.mondoo.com/cnspec/internal/reportfixture"
	"go.mondoo.com/cnspec/reports/reportdoc"
)

func TestBuildResults(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	assets := buildResults(coll)
	require.Len(t, assets, 1)
	a := assets[0]
	assert.Equal(t, "ubuntu:24.04", a.name)
	require.NotEmpty(t, a.policies)
	require.NotEmpty(t, a.checks)
	for i := 1; i < len(a.checks); i++ {
		assert.LessOrEqual(t, outcomeRank[a.checks[i-1].outcome], outcomeRank[a.checks[i].outcome], "findings first")
	}
	assert.Equal(t, reportdoc.OutcomeFail, a.checks[0].outcome)
	for _, p := range a.policies {
		assert.NotEmpty(t, p.checks, p.name)
	}

	// An asset that never produced a report still shows, with its error.
	sample := reportfixture.Sample()
	sample.Errors = map[string]string{"//assets/broken": "connection refused"}
	got := buildResults(sample)
	require.Len(t, got, 2)
	assert.Equal(t, "//assets/broken", got[1].name)
	assert.Equal(t, "connection refused", got[1].err)
	assert.Empty(t, got[1].checks)
}

func TestResultsPane(t *testing.T) {
	coll, err := reportfixture.UbuntuScan()
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "report.json")
	f, err := os.Create(path)
	require.NoError(t, err)
	require.NoError(t, reporter.WriteCollection(coll, f))
	require.NoError(t, f.Close())

	loaded, err := reporter.LoadCollectionFile(path)
	require.NoError(t, err)
	m := newModel(nil, Options{})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 50})
	m.showResults(loaded)
	r := m.results

	assert.Equal(t, 1, r.level, "a single asset opens on its policies")
	assert.Contains(t, m.View(), r.policy().name)

	m.Update(key("enter"))
	require.Equal(t, 2, r.level)
	check := r.policy().checks[0]
	view := m.View()
	assert.Contains(t, view, truncate(check.title, 20)[:10])
	assert.Contains(t, r.detailText(), check.outcome.Label())

	m.Update(key("left"))
	m.Update(key("left"))
	assert.Equal(t, 0, r.level)
	assert.Contains(t, m.View(), "1 assets")

	t.Chdir(t.TempDir())
	m.Update(key("Y"))
	assert.Contains(t, r.note, "wrote cnspec-report-")
	files, _ := filepath.Glob("cnspec-report-*.yaml")
	assert.Len(t, files, 1)

	m.Update(key("n"))
	assert.Equal(t, screenList, m.screen)
}
