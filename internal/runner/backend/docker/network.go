package docker

import (
	"context"
	"fmt"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/client"
	"github.com/rs/zerolog"
)

// createJobNetwork creates a dedicated bridge network for the job
func createJobNetwork(ctx context.Context, cli *client.Client, jobID int64, logger zerolog.Logger) (string, error) {
	networkName := fmt.Sprintf("buller-job-%d", jobID)

	logger.Info().Int64("job_id", jobID).Str("network", networkName).Msg("creating job network")

	resp, err := cli.NetworkCreate(ctx, networkName, types.NetworkCreate{
		Driver: "bridge",
		Labels: map[string]string{
			"buller.job.id":  fmt.Sprintf("%d", jobID),
			"buller.managed": "true",
		},
	})

	if err != nil {
		return "", fmt.Errorf("failed to create network: %w", err)
	}

	logger.Info().Int64("job_id", jobID).Str("network_id", shortID(resp.ID)).Msg("network created")
	return resp.ID, nil
}

// removeJobNetwork removes the job's network
func removeJobNetwork(ctx context.Context, cli *client.Client, networkID string, logger zerolog.Logger) error {
	if networkID == "" {
		return nil
	}

	logger.Info().Str("network_id", shortID(networkID)).Msg("removing job network")

	if err := cli.NetworkRemove(ctx, networkID); err != nil {
		return fmt.Errorf("failed to remove network: %w", err)
	}

	return nil
}

// CleanupStaleNetworks removes orphaned buller networks
func CleanupStaleNetworks(ctx context.Context, cli *client.Client, logger zerolog.Logger) error {
	logger.Info().Msg("cleaning up stale networks")

	networks, err := cli.NetworkList(ctx, types.NetworkListOptions{
		Filters: filters.NewArgs(
			filters.Arg("label", "buller.managed=true"),
		),
	})

	if err != nil {
		return fmt.Errorf("failed to list networks: %w", err)
	}

	for _, network := range networks {
		logger.Info().Str("network_id", shortID(network.ID)).Str("name", network.Name).Msg("removing stale network")
		if err := cli.NetworkRemove(ctx, network.ID); err != nil {
			logger.Warn().Err(err).Str("network_id", shortID(network.ID)).Msg("failed to remove stale network")
		}
	}

	logger.Info().Int("count", len(networks)).Msg("stale network cleanup complete")
	return nil
}
