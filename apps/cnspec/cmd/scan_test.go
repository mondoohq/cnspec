// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/scan"
	"go.mondoo.com/mql/cli/execruntime"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
)

func TestApplyAutoDiscoveredInventory_MergesIdDetectorForMatchingConnection(t *testing.T) {
	target := &inventory.Asset{
		Name:        "local-cli",
		Connections: []*inventory.Config{{Type: "local"}},
	}
	inv := &inventory.Inventory{Spec: &inventory.InventorySpec{Assets: []*inventory.Asset{
		{
			Name:        "local-scan",
			Connections: []*inventory.Config{{Type: "local"}},
			IdDetector:  []string{"hostname", "machine-id"},
		},
	}}}

	applyAutoDiscoveredInventory(target, inv)

	assert.Equal(t, []string{"hostname", "machine-id"}, target.IdDetector,
		"id_detector should be lifted from the matching inventory asset onto the CLI target")
	assert.Equal(t, []*inventory.Asset{target}, inv.Spec.Assets,
		"inventory should be narrowed to the CLI target so non-CLI assets aren't scanned")
}

func TestApplyAutoDiscoveredInventory_SkipsMergeWhenConnectionTypesDiffer(t *testing.T) {
	target := &inventory.Asset{
		Name:        "aws-cli",
		Connections: []*inventory.Config{{Type: "aws"}},
	}
	inv := &inventory.Inventory{Spec: &inventory.InventorySpec{Assets: []*inventory.Asset{
		{
			Name:        "local-scan",
			Connections: []*inventory.Config{{Type: "local"}},
			IdDetector:  []string{"hostname", "machine-id"},
		},
	}}}

	applyAutoDiscoveredInventory(target, inv)

	assert.Empty(t, target.IdDetector,
		"`cnspec scan aws ...` must not inherit id_detector from a sibling local-scan inventory")
	assert.Equal(t, []*inventory.Asset{target}, inv.Spec.Assets,
		"sibling local-scan asset must be dropped so it does not replace the AWS target")
}

func TestApplyAutoDiscoveredInventory_PreservesExplicitTargetIdDetector(t *testing.T) {
	target := &inventory.Asset{
		Name:        "local-cli",
		Connections: []*inventory.Config{{Type: "local"}},
		IdDetector:  []string{"hostname"},
	}
	inv := &inventory.Inventory{Spec: &inventory.InventorySpec{Assets: []*inventory.Asset{
		{
			Name:        "local-scan",
			Connections: []*inventory.Config{{Type: "local"}},
			IdDetector:  []string{"machine-id"},
		},
	}}}

	applyAutoDiscoveredInventory(target, inv)

	assert.Equal(t, []string{"hostname"}, target.IdDetector,
		"an id_detector list already on the CLI target wins over the auto-discovered inventory")
}

func TestApplyAutoDiscoveredInventory_HandlesEmptyInventory(t *testing.T) {
	target := &inventory.Asset{
		Name:        "local-cli",
		Connections: []*inventory.Config{{Type: "local"}},
	}
	inv := &inventory.Inventory{Spec: &inventory.InventorySpec{}}

	applyAutoDiscoveredInventory(target, inv)

	assert.Empty(t, target.IdDetector)
	assert.Equal(t, []*inventory.Asset{target}, inv.Spec.Assets)
}

func TestApplyAutoDiscoveredInventory_NilSafe(t *testing.T) {
	// Should not panic on any nil argument.
	applyAutoDiscoveredInventory(nil, nil)
	applyAutoDiscoveredInventory(&inventory.Asset{}, nil)
	applyAutoDiscoveredInventory(nil, &inventory.Inventory{Spec: &inventory.InventorySpec{}})
	applyAutoDiscoveredInventory(&inventory.Asset{}, &inventory.Inventory{})
}

func TestApplyAutoDiscoveredInventory_OnlyFirstMatchingAssetIsMergedIntoTarget(t *testing.T) {
	// Locks in the documented first-match-wins semantics on the break:
	// when multiple inventory assets share the CLI target's connection
	// type, only the first one's id_detector is lifted. If this behavior
	// ever changes (e.g. to merge across matches), the test should be
	// updated together with the comment in scan.go.
	target := &inventory.Asset{
		Name:        "local-cli",
		Connections: []*inventory.Config{{Type: "local"}},
	}
	inv := &inventory.Inventory{Spec: &inventory.InventorySpec{Assets: []*inventory.Asset{
		{
			Name:        "first-local",
			Connections: []*inventory.Config{{Type: "local"}},
			IdDetector:  []string{"hostname"},
		},
		{
			Name:        "second-local",
			Connections: []*inventory.Config{{Type: "local"}},
			IdDetector:  []string{"machine-id", "bios-uuid"},
		},
	}}}

	applyAutoDiscoveredInventory(target, inv)

	assert.Equal(t, []string{"hostname"}, target.IdDetector,
		"only the first matching inventory asset's id_detector should be lifted")
	assert.Equal(t, []*inventory.Asset{target}, inv.Spec.Assets,
		"second-local and all other inventory assets should be discarded")
}

// TestParallelismFlagDefaultsToAuto pins the contract behind the flag's zero
// value: unset means "let the scanner derive a default from the providers behind
// the root assets", not "scan sequentially". Restoring the old default of 1 would
// silently turn every scan sequential again without failing anything else.
func TestParallelismFlagDefaultsToAuto(t *testing.T) {
	flag := scanCmd.Flags().Lookup("parallelism")
	require.NotNil(t, flag, "--parallelism flag should be registered")
	assert.Equal(t, "0", flag.DefValue,
		"an unset --parallelism must reach the scanner as 0 so it resolves a provider default")
}

// TestOutputFlagKeepsEachValueWhole pins why outputValues reads the flag from
// cobra: every -o is one output, and its commas separate that output's options.
// Read through viper, the values below would come back as five separate terms.
func TestOutputFlagKeepsEachValueWhole(t *testing.T) {
	cmd := &cobra.Command{Use: "test"}
	cmd.Flags().StringArrayP("output", "o", []string{"compact"}, "")
	require.NoError(t, cmd.Flags().Parse([]string{"-o", "full,nodata", "-o", "sarif,file=r.sarif", "-o", "json"}))

	assert.Equal(t, []string{"full,nodata", "sarif,file=r.sarif", "json"}, outputValues(cmd))
}

func TestOutputFlagDefault(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	cmd := &cobra.Command{Use: "test"}
	cmd.Flags().StringArrayP("output", "o", []string{"compact"}, "")
	require.NoError(t, viper.BindPFlag("output", cmd.Flags().Lookup("output")))

	assert.Equal(t, []string{"compact"}, outputValues(cmd))
}

func TestOutputFromConfigFile(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	cmd := &cobra.Command{Use: "test"}
	cmd.Flags().StringArrayP("output", "o", []string{"compact"}, "")
	require.NoError(t, viper.BindPFlag("output", cmd.Flags().Lookup("output")))

	viper.Set("output", "full,nodata")
	assert.Equal(t, []string{"full,nodata"}, outputValues(cmd))

	viper.Set("output", []any{"compact", "sarif,file=r.sarif"})
	assert.Equal(t, []string{"compact", "sarif,file=r.sarif"}, outputValues(cmd))
}

// Synthetic: list values given with --props, as a scan passes the users and
// ports of the CIS NGINX properties. Read through viper, a value ending in "]"
// lost its closing bracket ("['www-data'") whenever it came last, and the
// property failed to compile. With one such value it always comes last.
func TestPropsFlagKeepsListValues(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want map[string]string
	}{
		{
			name: "one list value",
			args: []string{"--props", "nginxUserGroupsAllowed=['www-data']"},
			want: map[string]string{"nginxUserGroupsAllowed": "['www-data']"},
		},
		{
			name: "several values",
			args: []string{
				"--props", "nginxUserGroupsAllowed=['www-data']",
				"--props", "nginxAuthorizedListenPorts=['80', '443', '8443']",
				"--props", "nginxUserAccount='www-data'",
			},
			want: map[string]string{
				"nginxUserGroupsAllowed":     "['www-data']",
				"nginxAuthorizedListenPorts": "['80', '443', '8443']",
				"nginxUserAccount":           "'www-data'",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			cmd := &cobra.Command{Use: "test"}
			cmd.Flags().StringToString("props", nil, "")
			require.NoError(t, viper.BindPFlag("props", cmd.Flags().Lookup("props")))
			require.NoError(t, cmd.Flags().Parse(tc.args))

			assert.Equal(t, tc.want, propsValues(cmd))
		})
	}
}

// Without --props, the config file's props key still applies. Viper lowercases
// the keys of a map it reads, so the test uses a lowercase property name.
func TestPropsFromConfigFile(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	cmd := &cobra.Command{Use: "test"}
	cmd.Flags().StringToString("props", nil, "")
	require.NoError(t, viper.BindPFlag("props", cmd.Flags().Lookup("props")))

	viper.Set("props", map[string]any{"ports": "['80', '443']"})
	assert.Equal(t, map[string]string{"ports": "['80', '443']"}, propsValues(cmd))
}

func TestCicdRunCategory(t *testing.T) {
	const (
		cicd = inventory.AssetCategory_CATEGORY_CICD
		inv  = inventory.AssetCategory_CATEGORY_INVENTORY
	)
	gitlab := &execruntime.RuntimeEnv{Id: execruntime.GITLAB}

	// Synthetic: the GitLab CI variables a branch, merge request and default
	// branch pipeline set, per the GitLab documentation; no pipeline was run.
	tests := []struct {
		name     string
		explicit string
		env      *execruntime.RuntimeEnv
		branch   string
		want     inventory.AssetCategory
	}{
		{"default branch", "inventory", gitlab, "main", inv},
		{"feature branch", "inventory", gitlab, "feature", cicd},
		{"merge request pipeline", "inventory", gitlab, "", cicd},
		{"default branch, category forced", "cicd", gitlab, "main", cicd},
		{"kubernetes operator", "inventory", &execruntime.RuntimeEnv{Id: execruntime.K8S_OPERATOR}, "main", cicd},
		{"no environment, category forced", "cicd", nil, "", cicd},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CI_DEFAULT_BRANCH", "main")
			t.Setenv("CI_COMMIT_BRANCH", tc.branch)
			assert.Equal(t, tc.want, cicdRunCategory(tc.explicit, tc.env))
		})
	}
}

// A scan with report type error prints no report, so the log is the only place
// the reason for a failed asset shows up.
func TestLogAssetErrors(t *testing.T) {
	var buf bytes.Buffer
	prev := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() { log.Logger = prev })

	failed := &inventory.Asset{Name: "a-failed", Mrn: "//assets/failed"}
	unmatched := &inventory.Asset{Name: "b-unmatched", Mrn: "//assets/unmatched"}
	notApplicable := policy.NewAssetMatchError(unmatched.Mrn, "policies", "no-matching-policy", nil, nil)

	r := scan.NewErrorReporter()
	r.AddScanError(unmatched, notApplicable)
	r.AddScanError(failed, errors.New("connection refused"))
	logAssetErrors(r.Reports())

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	require.Len(t, lines, 2)
	entries := make([]map[string]string, len(lines))
	for i, line := range lines {
		require.NoError(t, json.Unmarshal([]byte(line), &entries[i]))
	}

	assert.Equal(t, map[string]string{
		"level":   "error",
		"error":   "connection refused",
		"asset":   "a-failed",
		"message": "could not complete scan for asset",
	}, entries[0])
	assert.Equal(t, "info", entries[1]["level"], "an asset no policy applies to did not fail")
	assert.Equal(t, "b-unmatched", entries[1]["asset"])
	assert.Equal(t, "no policy applies to the asset", entries[1]["message"])

	// The other report types print or log their errors themselves.
	buf.Reset()
	for _, r := range []scan.Reporter{scan.NewAggregateReporter(), scan.NewErrorReporter()} {
		logAssetErrors(r.Reports())
	}
	full := scan.NewAggregateReporter()
	full.AddScanError(failed, errors.New("connection refused"))
	logAssetErrors(full.Reports())
	logAssetErrors(nil)
	assert.Empty(t, buf.String())
}
