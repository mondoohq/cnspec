// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.mondoo.com/mql/providers-sdk/v1/inventory"
)

func TestDiskQueueClient_EnqueueDequeue(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "testdir")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir) // Clean up

	// Update the configuration to use the temporary directory
	testConfig := defaultDqueConfig
	testConfig.dir = tempDir

	completionChannel := make(chan struct{}, 50) // Channel to signal job completion

	handler := func(job *Job) {
		completionChannel <- struct{}{} // Signal completion
	}

	client, err := newDqueClient(testConfig, handler)
	if err != nil {
		t.Fatalf("Failed to create diskQueueClient: %v", err)
	}
	defer client.Stop()

	// Test Enqueue
	testJob := &Job{
		Inventory: &inventory.Inventory{
			Spec: &inventory.InventorySpec{
				Assets: []*inventory.Asset{
					{
						Connections: []*inventory.Config{
							{
								Type: "k8s",
								Options: map[string]string{
									"path": "./testdata/2pods.yaml",
								},
								Discover: &inventory.Discovery{
									Targets: []string{"auto"},
								},
							},
						},
						ManagedBy: "mondoo-operator-123",
					},
				},
			},
		},
	}
	for range 50 {
		client.Channel() <- *testJob
	}

	for range 50 {
		<-completionChannel
	}

	// Verify that all jobs have been processed
	if len(completionChannel) != 0 {
		t.Errorf("Expected handler to be called 50 times, but was called %d times", 50-len(completionChannel))
	}
}

func TestDiskQueueClient_StartsWithoutTheDefaultDirectory(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	taken := filepath.Join(t.TempDir(), "queue")
	if err := os.WriteFile(taken, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	config := defaultDqueConfig
	config.dir = taken

	handled := make(chan struct{}, 1)
	client, err := newDqueClient(config, func(*Job) { handled <- struct{}{} })
	if err != nil {
		t.Fatalf("Failed to create diskQueueClient: %v", err)
	}
	defer client.Stop()

	client.Channel() <- Job{}
	select {
	case <-handled:
	case <-time.After(10 * time.Second):
		t.Fatal("the job was not handled")
	}
}
