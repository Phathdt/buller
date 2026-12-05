package agent_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/docker/docker/client"
	"github.com/phathdt/buller/internal/runner/agent"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestContainerLifecycle_Integration tests the full lifecycle of an agent container
func TestContainerLifecycle_Integration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	ctx := context.Background()
	logger := zerolog.New(os.Stdout).With().Timestamp().Logger()

	// Create Docker client
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	require.NoError(t, err)
	defer cli.Close()

	// Create temporary workspace
	workspaceDir := fmt.Sprintf("/tmp/buller-test-%d", time.Now().Unix())
	require.NoError(t, os.MkdirAll(workspaceDir, 0755))
	defer os.RemoveAll(workspaceDir)

	// Create lifecycle manager
	lifecycle := agent.NewContainerLifecycle(1, workspaceDir, 8081, cli, logger)

	// Test: Start container
	t.Run("Start", func(t *testing.T) {
		err := lifecycle.Start(ctx, "ubuntu:22.04", "./ext")
		assert.NoError(t, err)
		assert.NotEmpty(t, lifecycle.ContainerID())

		// Verify container is running
		running, err := lifecycle.IsRunning(ctx)
		require.NoError(t, err)
		assert.True(t, running)
	})

	// Test: Monitor events (this will fail until we have real agent service)
	t.Run("Monitor", func(t *testing.T) {
		events, errCh, err := lifecycle.Monitor(ctx)
		assert.NoError(t, err)
		assert.NotNil(t, events)
		assert.NotNil(t, errCh)

		// Just verify channels are created, don't wait for events
		// since we don't have agent service running yet
	})

	// Test: Stop container
	t.Run("Stop", func(t *testing.T) {
		err := lifecycle.Stop(ctx)
		assert.NoError(t, err)

		// Verify container is stopped
		running, err := lifecycle.IsRunning(ctx)
		if err == nil {
			assert.False(t, running)
		}
		// Container might be removed, so error is acceptable
	})
}

// TestAgentClient_Integration tests HTTP communication with agent service
func TestAgentClient_Integration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	// This test requires a running agent service
	// Skip if service is not available
	t.Skip("requires running agent service")

	ctx := context.Background()
	logger := zerolog.New(os.Stdout).With().Timestamp().Logger()

	client := agent.NewAgentClient("http://localhost:8080", 30*time.Second, logger)

	// Test: Health check
	t.Run("Health", func(t *testing.T) {
		err := client.Health(ctx)
		assert.NoError(t, err)
	})

	// Test: Send message
	t.Run("SendMessage", func(t *testing.T) {
		resp, err := client.SendMessage(ctx, "Hello, agent!")
		require.NoError(t, err)
		assert.NotEmpty(t, resp.SessionID)
		assert.NotEmpty(t, resp.Response)
	})
}
