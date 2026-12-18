// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package backgroundjob

import (
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

// runUntilStopped drives Execute through a start and a stop the way the SCM
// does, and returns the priority class the process had when setup ran.
func runUntilStopped(t *testing.T, interactive bool) uint32 {
	t.Helper()

	original, err := windows.GetPriorityClass(windows.CurrentProcess())
	require.NoError(t, err)
	require.NoError(t, windows.SetPriorityClass(windows.CurrentProcess(), windows.NORMAL_PRIORITY_CLASS))
	t.Cleanup(func() {
		assert.NoError(t, windows.SetPriorityClass(windows.CurrentProcess(), original))
	})

	var duringSetup uint32
	var priorityErr error
	setupDone := make(chan struct{})
	handler := &windowsService{
		interactive: interactive,
		Setup: func() (*ServiceConfig, error) {
			defer close(setupDone)
			duringSetup, priorityErr = windows.GetPriorityClass(windows.CurrentProcess())
			return &ServiceConfig{Timer: time.Hour, FirstScanDelay: time.Hour, Scan: neverScan(t)}, nil
		},
	}

	requests := make(chan svc.ChangeRequest, 1)
	changes := make(chan svc.Status, 8)
	go func() {
		<-setupDone
		requests <- svc.ChangeRequest{Cmd: svc.Stop}
	}()
	_, code := handler.Execute(nil, requests, changes)

	require.Zero(t, code)
	require.NoError(t, priorityErr)
	return duringSetup
}

func TestExecute_ServiceRunsBelowNormal(t *testing.T) {
	got := runUntilStopped(t, false)
	assert.Equal(t, uint32(windows.BELOW_NORMAL_PRIORITY_CLASS), got)

	// The priority outlives Execute until cleanup, so a child started here
	// shows what a provider or PowerShell process started by a scan gets.
	out, err := exec.Command("powershell.exe", "-NoProfile", "-Command",
		"(Get-Process -Id $PID).PriorityClass").Output()
	require.NoError(t, err)
	assert.Equal(t, "BelowNormal", strings.TrimSpace(string(out)))
}

func TestExecute_InteractiveKeepsNormalPriority(t *testing.T) {
	got := runUntilStopped(t, true)
	assert.Equal(t, uint32(windows.NORMAL_PRIORITY_CLASS), got)
}
