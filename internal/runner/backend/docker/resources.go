package docker

import (
	"fmt"

	"github.com/docker/docker/api/types/container"
)

// buildContainerConfig creates container configuration with security settings
func buildContainerConfig(image string, labels map[string]string) *container.Config {
	return &container.Config{
		Image:        image,
		WorkingDir:   "/workspace",
		Labels:       labels,
		Tty:          false,
		AttachStdout: false, // We use exec for output
		AttachStderr: false,
		// Keep container running (we exec into it)
		Cmd: []string{"sleep", "infinity"},
	}
}

// buildHostConfig creates host config with resources and security.
// The job network must be attached at creation time: Docker refuses to connect
// a container that was created in "none" mode to a bridge network.
func buildHostConfig(workspaceHost, networkName string, cfg DockerConfig) *container.HostConfig {
	// Helper function for int64 pointer
	ptr := func(i int64) *int64 { return &i }

	return &container.HostConfig{
		// Resource limits
		Resources: container.Resources{
			NanoCPUs:  int64(cfg.CPUs * 1_000_000_000),   // Convert CPUs to NanoCPUs
			Memory:    cfg.MemoryGB * 1024 * 1024 * 1024, // Convert GB to bytes
			PidsLimit: ptr(cfg.PidsLimit),
		},

		// Workspace mount
		Binds: []string{
			fmt.Sprintf("%s:/workspace:rw", workspaceHost),
		},

		// Security: Drop all capabilities
		CapDrop: []string{"ALL"},

		// Security: Prevent privilege escalation
		SecurityOpt: []string{"no-new-privileges"},

		// Use default seccomp profile (no override needed)

		// Attach the per-job bridge network at creation
		NetworkMode: container.NetworkMode(networkName),

		// Logging
		LogConfig: container.LogConfig{
			Type: "json-file",
		},

		// Never auto-remove - we manage cleanup to preserve logs
		AutoRemove: false,
	}
}
