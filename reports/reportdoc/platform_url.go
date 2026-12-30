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

// The finding links use asset-page routes that both Mondoo consoles serve. An
// installation links either to the current console app (app.mondoo.com) or,
// where the app is not deployed, to the earlier console, and the asset URL does
// not say which. The earlier console renders /check?checkMrn=<mrn> and
// /advisories/<id> under the asset page itself; the app redirects both to its
// own finding page, /findings/<id>, keeping the query. The app's form would not
// open on the earlier console.

// CheckPlatformURL returns the page of a check's result on the asset in the
// Mondoo console, or "" when there is none to link to: the asset page's /check
// path, with the check MRN as checkMrn next to the asset page's query (space,
// region).
//
// Only MRNs the platform assigned are linked. A check compiled from a bundle
// loaded from a local file carries an MRN the scan made up under
// policy.LocalExecutionOwnerMrn, so it gets no link.
func CheckPlatformURL(asset *inventory.Asset, query *policy.Mquery) string {
	if query == nil || query.Mrn == "" || strings.HasPrefix(query.Mrn, policy.LocalExecutionOwnerMrn+"/") {
		return ""
	}
	u := assetPageURL(asset)
	if u == nil {
		return ""
	}
	u.Path += "/check"
	q := u.Query()
	q.Set("checkMrn", query.Mrn)
	u.RawQuery = q.Encode()
	return u.String()
}

// AdvisoryPlatformURL returns the page of an advisory on the asset in the Mondoo
// console, or "" when the asset has none: the asset page's /advisories/<id> path,
// the plain advisory ID (USN-1234-1) escaped into one path segment, and the
// asset page's query kept.
func AdvisoryPlatformURL(asset *inventory.Asset, advisoryID string) string {
	if advisoryID == "" {
		return ""
	}
	u := assetPageURL(asset)
	if u == nil {
		return ""
	}
	// Set the decoded and the encoded path together, so the ID stays one escaped
	// segment. url.JoinPath would also clean the path, collapsing an ID such as
	// "..".
	escaped := u.EscapedPath() + "/advisories/" + url.PathEscape(advisoryID)
	u.Path += "/advisories/" + advisoryID
	u.RawPath = escaped
	return u.String()
}

// assetPageURL parses the asset's console page, or returns nil when it has none.
func assetPageURL(asset *inventory.Asset) *url.URL {
	assetURL := AssetPlatformURL(asset)
	if assetURL == "" {
		return nil
	}
	u, err := url.Parse(assetURL)
	if err != nil {
		return nil
	}
	return u
}
