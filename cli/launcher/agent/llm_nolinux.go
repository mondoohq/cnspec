// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build !linux

package agent

// othersServer cannot tell here who runs a server.
func othersServer(int) bool { return false }
