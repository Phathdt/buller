package docker

import (
	"context"
	"os"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/client"
	"github.com/rs/zerolog"
)

const (
	// cleanupTimeout bounds all cleanup operations so a wedged Docker daemon
	// cannot hang the worker.
	cleanupTimeout = 2 * time.Minute
	// staleContainerGracePeriod protects containers that were just created by
	// a runner which has not written its first heartbeat yet.
	staleContainerGracePeriod = 2 * time.Minute
)

// cleanup handles container, network, and workspace removal
// FIX Bug #3: Uses context.Background() to avoid cancellation issues
// When a job times out, the parent context is cancelled, but we still need
// to clean up resources. Using a fresh context ensures cleanup always runs.
// keepWorkspace suppresses workspace removal so the runner worker can publish
// git changes from it after the container is gone; the worker removes the
// directory itself once publishing finishes.
func cleanup(cli *client.Client, containerID, networkID, workspaceDir string, keepWorkspace bool, logger zerolog.Logger) {
	// Use a fresh, bounded context for cleanup operations so a wedged daemon
	// cannot block the worker forever.
	cleanupCtx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()

	logger.Info().
		Str("container_id", shortID(containerID)).
		Str("network_id", shortID(networkID)).
		Str("workspace", workspaceDir).
		Msg("starting cleanup")

	// Stop container (10s timeout)
	timeout := 10
	if err := cli.ContainerStop(cleanupCtx, containerID, container.StopOptions{
		Timeout: &timeout,
	}); err != nil {
		logger.Warn().Err(err).Str("container_id", shortID(containerID)).Msg("failed to stop container")
	} else {
		logger.Info().Str("container_id", shortID(containerID)).Msg("container stopped")
	}

	// Remove container (force if still running)
	if err := cli.ContainerRemove(cleanupCtx, containerID, types.ContainerRemoveOptions{
		Force: true, // Force remove if still running
	}); err != nil {
		logger.Warn().Err(err).Str("container_id", shortID(containerID)).Msg("failed to remove container")
	} else {
		logger.Info().Str("container_id", shortID(containerID)).Msg("container removed")
	}

	// Remove network (if exists)
	if networkID != "" {
		if err := removeJobNetwork(cleanupCtx, cli, networkID, logger); err != nil {
			logger.Warn().Err(err).Str("network_id", shortID(networkID)).Msg("failed to remove network")
		}
	}

	// Remove workspace directory (unless the worker needs it for publishing)
	if keepWorkspace {
		logger.Info().Str("workspace", workspaceDir).Msg("workspace kept for runner publish flow")
	} else if err := os.RemoveAll(workspaceDir); err != nil {
		logger.Warn().Err(err).Str("workspace", workspaceDir).Msg("failed to remove workspace")
	} else {
		logger.Info().Str("workspace", workspaceDir).Msg("workspace removed")
	}

	logger.Info().Msg("cleanup complete")
}

// CleanupStaleContainers removes orphaned buller containers whose owning runner
// is no longer active. Runners sharing a Docker daemon must never remove each
// other's live job containers, so containers owned by an active runner (and
// containers created very recently) are skipped.
// Should be run on runner startup to clean up containers from crashed runners.
func CleanupStaleContainers(ctx context.Context, cli *client.Client, activeRunnerIDs map[string]bool, logger zerolog.Logger) error {
	logger.Info().Msg("cleaning up stale containers")

	containers, err := cli.ContainerList(ctx, types.ContainerListOptions{
		All: true,
		Filters: filters.NewArgs(
			filters.Arg("label", "buller.managed=true"),
		),
	})

	if err != nil {
		return err
	}

	removed := 0
	for _, c := range containers {
		owner := c.Labels["buller.runner.id"]
		if owner != "" && activeRunnerIDs[owner] {
			logger.Debug().
				Str("container_id", shortID(c.ID)).
				Str("owner", owner).
				Msg("skipping container owned by active runner")
			continue
		}

		// Avoid racing a runner that started a job moments ago but has not
		// written its first heartbeat yet.
		if time.Since(time.Unix(c.Created, 0)) < staleContainerGracePeriod {
			logger.Debug().
				Str("container_id", shortID(c.ID)).
				Msg("skipping recently created container")
			continue
		}

		logger.Info().
			Str("container_id", shortID(c.ID)).
			Str("status", c.State).
			Str("owner", owner).
			Msg("removing stale buller container")

		// Stop container if running
		timeout := 5
		if c.State == "running" {
			if err := cli.ContainerStop(ctx, c.ID, container.StopOptions{
				Timeout: &timeout,
			}); err != nil {
				logger.Warn().Err(err).Str("container_id", shortID(c.ID)).Msg("failed to stop stale container")
			}
		}

		// Remove container
		if err := cli.ContainerRemove(ctx, c.ID, types.ContainerRemoveOptions{
			Force: true,
		}); err != nil {
			logger.Warn().Err(err).Str("container_id", shortID(c.ID)).Msg("failed to remove stale container")
			continue
		}

		// Remove the job network that belonged to this container
		if jobID, ok := c.Labels["buller.job.id"]; ok && jobID != "" {
			networkName := "buller-job-" + jobID
			if err := cli.NetworkRemove(ctx, networkName); err != nil {
				logger.Debug().Err(err).Str("network", networkName).Msg("job network already removed or in use")
			}
		}
		removed++
	}

	logger.Info().Int("found", len(containers)).Int("removed", removed).Msg("stale container cleanup complete")
	return nil
}
