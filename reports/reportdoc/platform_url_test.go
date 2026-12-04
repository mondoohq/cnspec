// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reportdoc

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
)

// platformAssetURL has the form the platform returns for a synchronized asset.
const platformAssetURL = "https://console.mondoo.com/space/inventory/2JtqGyVTZULTW0uwQ5YxXW4nh6Y?region=eu&spaceId=dazzling-golick-767384"

func TestAssetPlatformURL(t *testing.T) {
	for _, tc := range []struct {
		name string
		url  string
		want string
	}{
		{"platform URL", platformAssetURL, platformAssetURL},
		{"console on another host",
			"https://mondoo.example.com/space/inventory/abc?spaceId=s",
			"https://mondoo.example.com/space/inventory/abc?spaceId=s"},
		{"inventory path not at the root",
			"https://example.com/wiki/space/inventory/abc?spaceId=s", ""},
		{"query re-encoded for embedding",
			"https://console.mondoo.com/space/inventory/abc?spaceId=a)b",
			"https://console.mondoo.com/space/inventory/abc?spaceId=a%29b"},
		{"no URL (incognito, not synchronized)", "", ""},
		{"not http", "javascript:alert(1)//space/inventory/abc", ""},
		{"no host", "https:///space/inventory/abc", ""},
		{"some other page", "https://cmdb.example.com/hosts/abc", ""},
		{"a page below the asset", "https://console.mondoo.com/space/inventory/abc/findings?spaceId=s", ""},
		{"the inventory list", "https://console.mondoo.com/space/inventory?spaceId=s", ""},
		{"unparsable", "https://console.mondoo.com/%zz", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, AssetPlatformURL(&inventory.Asset{Url: tc.url}))
		})
	}
	assert.Empty(t, AssetPlatformURL(nil))
}

func TestFindingPlatformURL(t *testing.T) {
	asset := &inventory.Asset{Url: platformAssetURL}

	// A check MRN travels as one path segment, its slashes escaped. This is the
	// URL the platform itself links the same finding with.
	assert.Equal(t,
		"https://console.mondoo.com/space/inventory/2JtqGyVTZULTW0uwQ5YxXW4nh6Y/findings/"+
			"%2F%2Fpolicy.api.mondoo.app%2Fqueries%2Fmondoo-linux-security-snmp-server-is-not-enabled"+
			"?region=eu&spaceId=dazzling-golick-767384",
		FindingPlatformURL(asset, "//policy.api.mondoo.app/queries/mondoo-linux-security-snmp-server-is-not-enabled"))

	// Advisory and CVE IDs are plain.
	assert.Equal(t,
		"https://console.mondoo.com/space/inventory/2JtqGyVTZULTW0uwQ5YxXW4nh6Y/findings/USN-1234-1?region=eu&spaceId=dazzling-golick-767384",
		FindingPlatformURL(asset, "USN-1234-1"))

	// An ID that is a dot segment is not resolved away into the asset's page.
	assert.Equal(t,
		"https://console.mondoo.com/space/inventory/2JtqGyVTZULTW0uwQ5YxXW4nh6Y/findings/..?region=eu&spaceId=dazzling-golick-767384",
		FindingPlatformURL(asset, ".."))

	assert.Empty(t, FindingPlatformURL(asset, ""))
	assert.Empty(t, FindingPlatformURL(&inventory.Asset{}, "USN-1234-1"))
	assert.Empty(t, FindingPlatformURL(&inventory.Asset{Url: "https://cmdb.example.com/hosts/abc"}, "USN-1234-1"))
}

func TestCheckPlatformURL(t *testing.T) {
	asset := &inventory.Asset{Url: platformAssetURL}

	assert.Equal(t,
		FindingPlatformURL(asset, "//policy.api.mondoo.app/queries/test-check"),
		CheckPlatformURL(asset, &policy.Mquery{Mrn: "//policy.api.mondoo.app/queries/test-check"}))
	assert.NotEmpty(t, CheckPlatformURL(asset, &policy.Mquery{Mrn: "//policy.api.mondoo.app/spaces/s/queries/custom-check"}))

	// A check from a local bundle has an MRN the scan made up.
	assert.Empty(t, CheckPlatformURL(asset, &policy.Mquery{Mrn: policy.LocalExecutionOwnerMrn + "/queries/test-check"}))
	assert.Empty(t, CheckPlatformURL(asset, &policy.Mquery{CodeId: "abc123=="}))
	assert.Empty(t, CheckPlatformURL(asset, nil))
	assert.Empty(t, CheckPlatformURL(&inventory.Asset{}, &policy.Mquery{Mrn: "//policy.api.mondoo.app/queries/test-check"}))
}
