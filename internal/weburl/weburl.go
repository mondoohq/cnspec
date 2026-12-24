// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package weburl tells web links apart from other text that is stored where a
// link is expected.
package weburl

import "net/url"

// Is reports whether s is an absolute http or https URL with a host.
func Is(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
