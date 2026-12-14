package docker

import (
	"github.com/phathdt/buller/internal/action"
	"github.com/phathdt/buller/internal/runner/checkout"
)

// ArtifactConfig holds S3-compatible artifact storage configuration
type ArtifactConfig struct {
	Bucket          string
	S3Region        string
	S3Endpoint      string
	AccessKeyID     string
	SecretAccessKey string
	RetentionDays   int
}

// DockerConfig holds configuration for Docker backend
type DockerConfig struct {
	Image       string  // Container base image (default: ubuntu:22.04)
	CPUs        float64 // CPU limit (default: 2.0)
	MemoryGB    int64   // Memory limit in GB (default: 2)
	PidsLimit   int64   // Max PIDs/processes (default: 1024)
	NetworkMode string  // Network mode: "bridge" or "none" (default: bridge)
	RunnerID    string  // Owning runner; used to scope stale-container cleanup

	// Action resolver — required for uses: steps. If nil, action steps return an error.
	Resolver *action.Resolver

	// ExtDir is the host path to the built-in extensions directory (ext/).
	// If non-empty, it will be symlinked into each job's workspace for local action resolution.
	ExtDir string

	// ArtifactConfig holds S3 storage configuration. If nil, artifact collection is disabled.
	ArtifactConfig *ArtifactConfig

	// CheckoutToken is the GitHub PAT used by the runner to pre-clone the job
	// repository into the workspace BEFORE the job container starts. When set,
	// the in-container checkout action fast-paths out (workspace already populated).
	// This token must NEVER be injected into the job container environment.
	//
	// Deprecated: superseded by CheckoutClient when EDGE_CP_TOKEN and EDGE_URL are
	// both set. CheckoutToken remains as a direct fallback for deployments without
	// an Edge Gateway.
	CheckoutToken string

	// CheckoutClient fetches the checkout PAT from the Edge Gateway at request
	// time. When non-nil, it takes precedence over CheckoutToken so that GitHub
	// credentials are owned exclusively by the Edge Gateway. When nil the runner
	// falls back to CheckoutToken.
	CheckoutClient *checkout.GitHubTokenClient
}

// DefaultDockerConfig returns default Docker backend configuration
func DefaultDockerConfig() DockerConfig {
	return DockerConfig{
		Image:       "ubuntu:22.04",
		CPUs:        2.0,
		MemoryGB:    2,
		PidsLimit:   1024,
		NetworkMode: "bridge", // Default: has network access
	}
}

