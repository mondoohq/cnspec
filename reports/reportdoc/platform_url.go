// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reportdoc

import (
	"net/url"
	"regexp"
	"strings"

	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
)

// assetPagePath matches the path of an asset's page in the Mondoo console,
// /space/inventory/<asset id>. The platform resolves that absolute path against
// the console's host, so it is the whole path of every asset URL it issues.
var assetPagePath = regexp.MustCompile(`^/space/inventory/[A-Za-z0-9_-]+$`)

// AssetPlatformURL returns the asset's page in the Mondoo console, or "" when the
// asset has none.
//
// The platform returns this URL when a scan synchronizes the asset with it, so it
// is empty for an incognito scan and for a scan that never reached the platform.
// An inventory file can set the same field to any value, so the URL is used only
// when it has the form the platform issues: http(s), with the path
// /space/inventory/<asset id>. Finding links are derived by extending that path,
// which is meaningless on any other page.
func AssetPlatformURL(asset *inventory.Asset) string {
	if asset == nil || asset.Url == "" {
		return ""
	}
	u, err := url.Parse(asset.Url)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	if !assetPagePath.MatchString(u.Path) {
		return ""
	}
	// Re-encode the query so the URL is safe to embed in markdown. The platform
	// already issues it in this encoding, so its URLs come back unchanged.
	u.RawQuery = u.Query().Encode()
	return u.String()
}

// FindingPlatformURL returns the page of one finding on the asset in the Mondoo
// console, or "" when the asset has no console page. findingID is a check MRN or
// a plain CVE or advisory ID (CVE-2023-0286, USN-1234-1); the console tells them
// apart by their form.
//
// The URL is the asset's page with /findings/<findingID> appended, the ID escaped
// into a single path segment, and the asset page's query (space, region) kept.
// That is the URL the platform builds for a finding on an asset.
func FindingPlatformURL(asset *inventory.Asset, findingID string) string {
	assetURL := AssetPlatformURL(asset)
	if assetURL == "" || findingID == "" {
		return ""
	}
	u, err := url.Parse(assetURL)
	if err != nil {
		return ""
	}
	// Set the decoded and the encoded path together: an MRN contains slashes, and
	// only RawPath keeps them escaped as %2F within the one segment. url.JoinPath
	// would also clean the path, collapsing an ID such as "..".
	escaped := u.EscapedPath() + "/findings/" + url.PathEscape(findingID)
	u.Path += "/findings/" + findingID
	u.RawPath = escaped
	return u.String()
}

// CheckPlatformURL returns the page of a check's result on the asset in the
// Mondoo console, or "" when there is none to link to.
//
// Only MRNs the platform assigned are linked. A check compiled from a bundle
// loaded from a local file carries an MRN the scan made up under
// policy.LocalExecutionOwnerMrn, so it gets no link.
func CheckPlatformURL(asset *inventory.Asset, query *policy.Mquery) string {
	if query == nil || query.Mrn == "" || strings.HasPrefix(query.Mrn, policy.LocalExecutionOwnerMrn+"/") {
		return ""
	}
	return FindingPlatformURL(asset, query.Mrn)
}
