// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
)

// testCatalog has a platform with two kinds and no runtime, as an OS
// platform, and two platforms with one kind and one runtime, as an API.
var testCatalog = []*plugin.PlatformInfo{
	{Name: "ubuntu", Family: []string{"debian", "linux", "unix", "os"}, Kind: []string{"baremetal", "container"}},
	{Name: "tailscale-org", Family: []string{"tailscale"}, Kind: []string{"api"}, Runtime: []string{"tailscale"}},
	{Name: "tailscale-device", Family: []string{"tailscale"}, Kind: []string{"api"}, Runtime: []string{"tailscale"}},
}

func TestCatalogSchema(t *testing.T) {
	catalog := catalogSchema(schema)
	asset := catalog.Lookup("asset")
	require.NotNil(t, asset)
	assert.ElementsMatch(t, []string{"platform", "family", "kind", "runtime"}, slices.Collect(maps.Keys(asset.Fields)))
	assert.Len(t, catalog.AllResources(), 1)
}

func TestCatalogAssets(t *testing.T) {
	assert.Equal(t, []catalogAsset{
		{"platform": "ubuntu", "family": []any{"debian", "linux", "unix", "os"}, "kind": "baremetal"},
		{"platform": "ubuntu", "family": []any{"debian", "linux", "unix", "os"}, "kind": "container"},
		{"platform": "tailscale-org", "family": []any{"tailscale"}, "kind": "api", "runtime": "tailscale"},
		{"platform": "tailscale-device", "family": []any{"tailscale"}, "kind": "api", "runtime": "tailscale"},
	}, catalogAssets(testCatalog))
}
