// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build linux

package procstats

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseStatNameWithSpacesAndParens(t *testing.T) {
	// The command name can hold spaces and parentheses; fields are counted
	// from the last closing parenthesis.
	raw := []byte("4242 (my (odd) name) S 1 4242 4242 0 -1 4194560 100 0 0 0 250 50 30 20 20 0 4 0 123456 1000000 2048 18446744073709551615 0 0 0 0 0 0 0 0 0 0 0 0 17 1 0 0 0 0 0")
	p, ok := parseStat(raw)
	require.True(t, ok)
	assert.Equal(t, "my (odd) name", p.Name)
	assert.Equal(t, 1, p.PPid)
	assert.Equal(t, 3*time.Second, p.CPU)                // (250+50)/100
	assert.Equal(t, 500*time.Millisecond, p.ChildrenCPU) // (30+20)/100
	assert.Equal(t, int64(123456), p.Start)
	assert.Equal(t, 2048*pageSize, p.RSS)
}

func TestParseStatRejectsGarbage(t *testing.T) {
	_, ok := parseStat([]byte("no parens here"))
	assert.False(t, ok)
	_, ok = parseStat([]byte("1 (x) S 1 2"))
	assert.False(t, ok)
}

func TestParseProcStat(t *testing.T) {
	raw := []byte("cpu  100 0 50 800 50 0 0 0 0 0\ncpu0 50 0 25 400 25 0 0 0 0 0\ncpu1 50 0 25 400 25 0 0 0 0 0\nintr 1\n")
	busy, total, n, ok := parseProcStat(raw)
	require.True(t, ok)
	assert.Equal(t, 2, n)
	assert.Equal(t, 10*time.Second, total)
	// idle and iowait are not busy.
	assert.Equal(t, 1500*time.Millisecond, busy)
}

func TestParseStatusKB(t *testing.T) {
	raw := []byte("Name:\tcnspec\nVmHWM:\t  204800 kB\nVmRSS:\t  102400 kB\n")
	assert.Equal(t, uint64(204800*1024), parseStatusKB(raw, "VmHWM:"))
	assert.Equal(t, uint64(0), parseStatusKB(raw, "VmSwap:"))
}

func TestCgroupPathAndSharing(t *testing.T) {
	p, ok := cgroupV2Path([]byte("12:cpu:/ignored\n0::/system.slice/cnspec.service\n"))
	require.True(t, ok)
	assert.Equal(t, "/system.slice/cnspec.service", p)

	assert.False(t, cgroupIsShared("/"), "a container's own namespace is cnspec's")
	assert.False(t, cgroupIsShared("/system.slice/cnspec.service"))
	assert.False(t, cgroupIsShared("/system.slice/mondoo-client.service"))
	assert.True(t, cgroupIsShared("/user.slice/user-1000.slice/session-3.scope"))
	assert.True(t, cgroupIsShared("/system.slice/cron.service"))
}
