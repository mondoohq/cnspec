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
const platformAssetURL = "https://app.mondoo.com/space/inventory/2JtqGyVTZULTW0uwQ5YxXW4nh6Y?region=eu&spaceId=dazzling-golick-767384"

// privateAssetURL is the same page on a private instance, which has its own host
// and no region parameter.
const privateAssetURL = "https://mondoo.example.com/space/inventory/2JtqGyVTZULTW0uwQ5YxXW4nh6Y?spaceId=dazzling-golick-767384"

func TestAssetPlatformURL(t *testing.T) {
	for _, tc := range []struct {
		name string
		url  string
		want string
	}{
		{"platform URL", platformAssetURL, platformAssetURL},
		{"private instance", privateAssetURL, privateAssetURL},
		{"query re-encoded for embedding",
			"https://app.mondoo.com/space/inventory/abc?spaceId=a)b",
			"https://app.mondoo.com/space/inventory/abc?spaceId=a%29b"},
		{"inventory path not at the root",
			"https://example.com/wiki/space/inventory/abc?spaceId=s", ""},
		{"no URL (incognito, not synchronized)", "", ""},
		{"not http", "javascript:alert(1)//space/inventory/abc", ""},
		{"no host", "https:///space/inventory/abc", ""},
		{"some other page", "https://cmdb.example.com/hosts/abc", ""},
		{"a page below the asset", "https://app.mondoo.com/space/inventory/abc/findings?spaceId=s", ""},
		{"the inventory list", "https://app.mondoo.com/space/inventory?spaceId=s", ""},
		{"unparsable", "https://app.mondoo.com/%zz", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, AssetPlatformURL(&inventory.Asset{Url: tc.url}))
		})
	}
	assert.Empty(t, AssetPlatformURL(nil))
}

func TestCheckPlatformURL(t *testing.T) {
	const checkMrn = "//policy.api.mondoo.app/queries/mondoo-linux-security-snmp-server-is-not-enabled"
	check := &policy.Mquery{Mrn: checkMrn}

	// The check MRN travels as the checkMrn parameter, next to the asset page's
	// own query; the host is the one the platform issued.
	assert.Equal(t,
		"https://app.mondoo.com/space/inventory/2JtqGyVTZULTW0uwQ5YxXW4nh6Y/check"+
			"?checkMrn=%2F%2Fpolicy.api.mondoo.app%2Fqueries%2Fmondoo-linux-security-snmp-server-is-not-enabled"+
			"&region=eu&spaceId=dazzling-golick-767384",
		CheckPlatformURL(&inventory.Asset{Url: platformAssetURL}, check))
	assert.Equal(t,
		"https://mondoo.example.com/space/inventory/2JtqGyVTZULTW0uwQ5YxXW4nh6Y/check"+
			"?checkMrn=%2F%2Fpolicy.api.mondoo.app%2Fqueries%2Fmondoo-linux-security-snmp-server-is-not-enabled"+
			"&spaceId=dazzling-golick-767384",
		CheckPlatformURL(&inventory.Asset{Url: privateAssetURL}, check))

	asset := &inventory.Asset{Url: platformAssetURL}
	assert.NotEmpty(t, CheckPlatformURL(asset, &policy.Mquery{Mrn: "//policy.api.mondoo.app/spaces/s/queries/custom-check"}))

	// A check from a local bundle has an MRN the scan made up.
	assert.Empty(t, CheckPlatformURL(asset, &policy.Mquery{Mrn: policy.LocalExecutionOwnerMrn + "/queries/test-check"}))
	assert.Empty(t, CheckPlatformURL(asset, &policy.Mquery{CodeId: "abc123=="}))
	assert.Empty(t, CheckPlatformURL(asset, nil))
	assert.Empty(t, CheckPlatformURL(&inventory.Asset{}, check))
	assert.Empty(t, CheckPlatformURL(&inventory.Asset{Url: "https://cmdb.example.com/hosts/abc"}, check))
}

func TestAdvisoryPlatformURL(t *testing.T) {
	assert.Equal(t,
		"https://app.mondoo.com/space/inventory/2JtqGyVTZULTW0uwQ5YxXW4nh6Y/advisories/USN-1234-1?region=eu&spaceId=dazzling-golick-767384",
		AdvisoryPlatformURL(&inventory.Asset{Url: platformAssetURL}, "USN-1234-1"))
	assert.Equal(t,
		"https://mondoo.example.com/space/inventory/2JtqGyVTZULTW0uwQ5YxXW4nh6Y/advisories/RHSA-2024:1234?spaceId=dazzling-golick-767384",
		AdvisoryPlatformURL(&inventory.Asset{Url: privateAssetURL}, "RHSA-2024:1234"))

	asset := &inventory.Asset{Url: platformAssetURL}
	// An ID is one escaped segment, and a dot segment is not resolved away into
	// the asset's page.
	assert.Equal(t,
		"https://app.mondoo.com/space/inventory/2JtqGyVTZULTW0uwQ5YxXW4nh6Y/advisories/a%2Fb?region=eu&spaceId=dazzling-golick-767384",
		AdvisoryPlatformURL(asset, "a/b"))
	assert.Equal(t,
		"https://app.mondoo.com/space/inventory/2JtqGyVTZULTW0uwQ5YxXW4nh6Y/advisories/..?region=eu&spaceId=dazzling-golick-767384",
		AdvisoryPlatformURL(asset, ".."))

	assert.Empty(t, AdvisoryPlatformURL(asset, ""))
	assert.Empty(t, AdvisoryPlatformURL(&inventory.Asset{}, "USN-1234-1"))
}
