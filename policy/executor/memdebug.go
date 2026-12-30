// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package executor

import "go.mondoo.com/cnspec/policy/executor/internal"

// SetQueryMemoryLogging turns on or off a heap reading logged after every
// query. Each reading stops the world, so only an extended support bundle
// turns it on.
func SetQueryMemoryLogging(on bool) {
	internal.SetMemDebug(on)
}
