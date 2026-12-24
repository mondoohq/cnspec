// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package internal

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql/llx"
)

func TestExecutionManagerRecoversPanic(t *testing.T) {
	runQueue := make(chan runQueueItem, 1)
	resultChan := make(chan *llx.RawResult, 1)
	em := newExecutionManager(nil, runQueue, resultChan, time.Second, false)
	em.Start()

	// A nil code bundle panics inside executeCodeBundle. The manager must
	// recover and surface it as an unrecoverable error instead of crashing.
	runQueue <- runQueueItem{}

	select {
	case err := <-em.Err():
		require.ErrorContains(t, err, "panic during query execution")
	case <-time.After(5 * time.Second):
		t.Fatal("expected the execution manager to report the panic as an error")
	}

	em.Stop()
}

func TestExecutionManagerReportsPanics(t *testing.T) {
	original := reportRecoveredPanicFn
	defer func() { reportRecoveredPanicFn = original }()

	for _, disabled := range []bool{false, true} {
		reports := 0
		reportRecoveredPanicFn = func(string, string, string, any, []byte, map[string]string) { reports++ }

		builder := NewBuilder()
		if disabled {
			builder.WithoutErrorReports()
		}
		ge, err := builder.Build(nil, "")
		require.NoError(t, err)
		em := ge.executionManager
		em.Start()
		em.runQueue <- runQueueItem{} // panics, it has no code bundle
		select {
		case err := <-em.Err():
			require.Error(t, err)
		case <-time.After(5 * time.Second):
			t.Fatal("expected an error")
		}
		em.Stop()
		if disabled {
			require.Zero(t, reports)
		} else {
			require.Equal(t, 1, reports)
		}
	}
}
