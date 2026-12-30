// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build linux

package adapter

import (
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A CLI is started in a group of its own, and dies with the adapter.
func TestCLIDiesWithTheAdapter(t *testing.T) {
	cmd := Options{}.exec([]string{"true"}, t.TempDir())
	if assert.NotNil(t, cmd.SysProcAttr) {
		assert.True(t, cmd.SysProcAttr.Setpgid)
		assert.Equal(t, syscall.SIGKILL, cmd.SysProcAttr.Pdeathsig)
	}
}
