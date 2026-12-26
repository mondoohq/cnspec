// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package errorreport says whether a scan reports its errors and panics to
// Mondoo Platform. The health package sends a report whenever a service account
// is configured, and does not know that a scan is incognito.
package errorreport

import "context"

type disabledKey struct{}

// Disable returns a context for a scan that sends no error reports.
func Disable(ctx context.Context) context.Context {
	return context.WithValue(ctx, disabledKey{}, true)
}

// Enabled reports whether the scan of ctx sends error reports.
func Enabled(ctx context.Context) bool {
	disabled, _ := ctx.Value(disabledKey{}).(bool)
	return !disabled
}
