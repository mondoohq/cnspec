// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package assetcopy copies assets for places that store or send them, which need
// to know what an asset is but never connect to it.
package assetcopy

import "go.mondoo.com/mql/providers-sdk/v1/inventory"

// WithoutCredentials returns the asset without the credentials of its
// connections and those of the assets it refers to. The scan still connects
// with the asset it is given, so that one is never changed: if there is
// something to leave out, the result is a copy.
func WithoutCredentials(asset *inventory.Asset) *inventory.Asset {
	if !hasCredentials(asset) {
		return asset
	}
	res := asset.CloneVT()
	clearCredentials(res)
	return res
}

// AllWithoutCredentials applies WithoutCredentials to the values of a map.
func AllWithoutCredentials[K comparable](assets map[K]*inventory.Asset) map[K]*inventory.Asset {
	if assets == nil {
		return nil
	}
	res := make(map[K]*inventory.Asset, len(assets))
	for k, asset := range assets {
		res[k] = WithoutCredentials(asset)
	}
	return res
}

func hasCredentials(asset *inventory.Asset) bool {
	for _, conn := range asset.GetConnections() {
		if len(conn.GetCredentials()) > 0 {
			return true
		}
	}
	for _, related := range asset.GetRelatedAssets() {
		if hasCredentials(related) {
			return true
		}
	}
	for _, rel := range asset.GetRelationships() {
		if hasCredentials(rel.GetAsset()) {
			return true
		}
	}
	return false
}

func clearCredentials(asset *inventory.Asset) {
	for _, conn := range asset.GetConnections() {
		if conn != nil {
			conn.Credentials = nil
		}
	}
	for _, related := range asset.GetRelatedAssets() {
		clearCredentials(related)
	}
	for _, rel := range asset.GetRelationships() {
		clearCredentials(rel.GetAsset())
	}
}
