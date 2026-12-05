package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
	"github.com/docker/go-connections/nat"
	"github.com/rs/zerolog"
)

// ContainerLifecycle manages Docker container lifecycle for agent service
type ContainerLifecycle struct {
	jobID       int64
	containerID string
	workspace   string
	port        int
	client      *client.Client
	logger      zerolog.Logger
}

// NewContainerLifecycle creates a new container lifecycle manager
func NewContainerLifecycle(jobID int64, workspace string, port int, cli *client.Client, logger zerolog.Logger) *ContainerLifecycle {
	return &ContainerLifecycle{
		jobID:     jobID,
		workspace: workspace,
		port:      port,
		client:    cli,
		logger:    logger.With().Int64("job_id", jobID).Str("component", "container_lifecycle").Logger(),
	}
}

// Start creates and starts the container with agent service
func (c *ContainerLifecycle) Start(ctx context.Context, image string, extDir string) error {
	c.logger.Info().Msg("starting container for agent service")

	containerConfig := &container.Config{
		Image: image,
		Env: []string{
			fmt.Sprintf("PORT=%d", c.port),
			fmt.Sprintf("WORKSPACE_DIR=%s", "/workspace"),
			"CLAUDE_MODEL=my-opus[1m]", // Default model, can be overridden
		},
		WorkingDir: "/workspace",
		Cmd: []string{
			"/bin/bash", "-c",
			fmt.Sprintf(
				"cd /ext/claude-interact/src/typescript && npm ci && npm run build && node dist/server.js",
			),
		},
	}

	hostConfig := &container.HostConfig{
		Binds: []string{
			fmt.Sprintf("%s:/workspace", c.workspace),
			fmt.Sprintf("%s:/ext", extDir),
		},
		PortBindings: nat.PortMap{
			nat.Port(fmt.Sprintf("%d/tcp", c.port)): []nat.PortBinding{
				{HostIP: "0.0.0.0", HostPort: fmt.Sprintf("%d", c.port)},
			},
		},
		AutoRemove: false, // Keep container for debugging
	}

	resp, err := c.client.ContainerCreate(ctx, containerConfig, hostConfig, nil, nil, fmt.Sprintf("buller-job-%d-agent", c.jobID))
	if err != nil {
		return fmt.Errorf("create container: %w", err)
	}

	c.containerID = resp.ID
	c.logger.Info().Str("container_id", c.containerID).Msg("container created")

	if err := c.client.ContainerStart(ctx, c.containerID, types.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start container: %w", err)
	}

	c.logger.Info().Str("container_id", c.containerID).Msg("container started")
	return nil
}

// Stop gracefully stops the container
func (c *ContainerLifecycle) Stop(ctx context.Context) error {
	if c.containerID == "" {
		return nil
	}

	c.logger.Info().Str("container_id", c.containerID).Msg("stopping container")

	timeout := 30
	if err := c.client.ContainerStop(ctx, c.containerID, container.StopOptions{Timeout: &timeout}); err != nil {
		c.logger.Warn().Err(err).Msg("failed to stop container gracefully, will force remove")
	}

	// Remove container
	if err := c.client.ContainerRemove(ctx, c.containerID, types.ContainerRemoveOptions{Force: true}); err != nil {
		return fmt.Errorf("remove container: %w", err)
	}

	c.logger.Info().Msg("container stopped and removed")
	return nil
}

// Restart stops and starts the container with same workspace
func (c *ContainerLifecycle) Restart(ctx context.Context, image string, extDir string) error {
	c.logger.Info().Msg("restarting container")

	if err := c.Stop(ctx); err != nil {
		return fmt.Errorf("stop container: %w", err)
	}

	if err := c.Start(ctx, image, extDir); err != nil {
		return fmt.Errorf("start container: %w", err)
	}

	return nil
}

// Event represents a structured event from container
type Event struct {
	Type string                 `json:"type"`
	Data map[string]interface{} `json:"data"`
}

// Monitor streams container logs and parses structured events
func (c *ContainerLifecycle) Monitor(ctx context.Context) (<-chan Event, <-chan error, error) {
	if c.containerID == "" {
		return nil, nil, fmt.Errorf("container not started")
	}

	eventCh := make(chan Event, 100)
	errCh := make(chan error, 1)

	logOpts := types.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     true,
		Timestamps: false,
	}

	logs, err := c.client.ContainerLogs(ctx, c.containerID, logOpts)
	if err != nil {
		return nil, nil, fmt.Errorf("get container logs: %w", err)
	}

	go func() {
		defer close(eventCh)
		defer close(errCh)
		defer logs.Close()

		buf := make([]byte, 8192)
		for {
			select {
			case <-ctx.Done():
				return
			default:
				n, err := logs.Read(buf)
				if err != nil {
					if err != io.EOF {
						errCh <- fmt.Errorf("read logs: %w", err)
					}
					return
				}

				// Docker multiplexes stdout/stderr with 8-byte header
				// Format: [stream_type][0][0][0][size][size][size][size][data]
				if n < 8 {
					continue
				}

				// Parse lines from data
				data := string(buf[8:n])
				lines := strings.Split(data, "\n")

				for _, line := range lines {
					line = strings.TrimSpace(line)
					if line == "" {
						continue
					}

					// Check for structured event: EVENT: {...}
					if strings.HasPrefix(line, "EVENT: ") {
						eventJSON := strings.TrimPrefix(line, "EVENT: ")

						// Parse JSON event
						var event Event
						if err := json.Unmarshal([]byte(eventJSON), &event); err != nil {
							c.logger.Warn().
								Err(err).
								Str("event_json", eventJSON).
								Msg("failed to parse event JSON")
							continue
						}

						// Send to event channel
						select {
						case eventCh <- event:
							c.logger.Debug().
								Str("type", event.Type).
								Interface("data", event.Data).
								Msg("event sent to channel")
						case <-ctx.Done():
							return
						}
					}

					// Log all output
					c.logger.Debug().Str("output", line).Msg("container output")
				}
			}
		}
	}()

	return eventCh, errCh, nil
}

// WaitForHealth polls the container until it's healthy or timeout
func (c *ContainerLifecycle) WaitForHealth(ctx context.Context, healthCheckURL string, timeout time.Duration) error {
	c.logger.Info().Str("url", healthCheckURL).Msg("waiting for agent service to be ready")

	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if time.Now().After(deadline) {
				return fmt.Errorf("health check timeout after %v", timeout)
			}

			// Check via HTTP client (will be implemented in agent_client.go)
			// For now, just check if container is running
			inspect, err := c.client.ContainerInspect(ctx, c.containerID)
			if err != nil {
				return fmt.Errorf("inspect container: %w", err)
			}

			if inspect.State.Running {
				// Wait a bit more for service to actually start
				time.Sleep(5 * time.Second)
				c.logger.Info().Msg("container is running, assuming service ready")
				return nil
			}

			if inspect.State.ExitCode != 0 {
				return fmt.Errorf("container exited with code %d", inspect.State.ExitCode)
			}
		}
	}
}

// IsRunning checks if the container is currently running
func (c *ContainerLifecycle) IsRunning(ctx context.Context) (bool, error) {
	if c.containerID == "" {
		return false, nil
	}

	inspect, err := c.client.ContainerInspect(ctx, c.containerID)
	if err != nil {
		return false, fmt.Errorf("inspect container: %w", err)
	}

	return inspect.State.Running, nil
}

// ContainerID returns the Docker container ID
func (c *ContainerLifecycle) ContainerID() string {
	return c.containerID
}
