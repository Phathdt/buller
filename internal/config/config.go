package config

import (
	"os"
	"strconv"
)

// Config holds application configuration
type Config struct {
	DatabaseURL string
	Port        string
	RunnerName  string
	Backend     string // "docker" or "kubernetes"

	// Docker-specific configuration
	DockerImage       string  // Default: "ubuntu:22.04"
	DockerCPUs        float64 // Default: 2.0
	DockerMemoryGB    int64   // Default: 2
	DockerPidsLimit   int64   // Default: 1024
	DockerNetworkMode string  // Default: "bridge", can be "none"

	// Action resolver configuration
	ActionCacheDir      string // Default: ~/.cache/buller/actions
	ActionRegistryURL   string // Default: https://github.com
	ActionRegistryToken string // Optional: bearer token for private registries

	// Built-in extensions directory (ext/). Symlinked into each job's workspace
	// so that local action refs like `uses: ./ext/checkout` resolve correctly.
	// Default: ./ext relative to working directory; override with BULLER_EXT_DIR.
	ExtDir string

	// S3-compatible artifact storage
	ArtifactBucket              string // default: buller-artifacts
	ArtifactS3Endpoint          string // default: empty (AWS S3), set http://localhost:4566 for Floci
	ArtifactS3Region            string // default: us-east-1
	ArtifactAccessKeyID         string // AWS_ACCESS_KEY_ID or Floci creds
	ArtifactSecretAccessKey     string // AWS_SECRET_ACCESS_KEY
	ArtifactRetentionDays       int    // default: 90

	// Edge Gateway
	EdgePort      string // EDGE_PORT, default "9090"
	EdgeJWTSecret string // EDGE_JWT_SECRET, required (validated in cmd/edge/app.go)

	// LLM Gateway
	AnthropicAPIKey string // ANTHROPIC_API_KEY — only present in Edge Gateway env, never injected into job containers
	AnthropicBaseURL string // ANTHROPIC_BASE_URL, optional override for the upstream base URL
}

// Load reads configuration from environment variables
func Load() *Config {
	return &Config{
		DatabaseURL:     getEnv("DATABASE_URL", "postgres://buller:buller_password@localhost:5432/buller?sslmode=disable"),
		Port:            getEnv("PORT", "8080"),
		RunnerName:      getEnv("RUNNER_NAME", ""),
		Backend:           getEnv("BULLER_BACKEND", "docker"),
		DockerImage:       getEnv("BULLER_DOCKER_IMAGE", "ubuntu:22.04"),
		DockerCPUs:        getEnvFloat("BULLER_DOCKER_CPUS", 2.0),
		DockerMemoryGB:    getEnvInt("BULLER_DOCKER_MEMORY_GB", 2),
		DockerPidsLimit:   getEnvInt("BULLER_DOCKER_PIDS_LIMIT", 1024),
		DockerNetworkMode: getEnv("BULLER_DOCKER_NETWORK_MODE", "bridge"),

		ActionCacheDir:      getEnv("BULLER_ACTION_CACHE_DIR", ""),
		ActionRegistryURL:   getEnv("BULLER_ACTION_REGISTRY_URL", "https://github.com"),
		ActionRegistryToken: getEnv("BULLER_ACTION_REGISTRY_TOKEN", ""),
		ExtDir:              getEnv("BULLER_EXT_DIR", "./ext"),

		ArtifactBucket:              getEnv("BULLER_ARTIFACT_BUCKET", "buller-artifacts"),
		ArtifactS3Endpoint:          getEnv("BULLER_ARTIFACT_S3_ENDPOINT", ""),
		ArtifactS3Region:            getEnv("BULLER_ARTIFACT_S3_REGION", "us-east-1"),
		ArtifactAccessKeyID:         getEnv("BULLER_ARTIFACT_ACCESS_KEY_ID", getEnv("AWS_ACCESS_KEY_ID", "")),
		ArtifactSecretAccessKey:     getEnv("BULLER_ARTIFACT_SECRET_ACCESS_KEY", getEnv("AWS_SECRET_ACCESS_KEY", "")),
		ArtifactRetentionDays:       int(getEnvInt("BULLER_ARTIFACT_RETENTION_DAYS", 90)),

		EdgePort:      getEnv("EDGE_PORT", "9090"),
		EdgeJWTSecret: getEnv("EDGE_JWT_SECRET", ""),

		AnthropicAPIKey:  getEnv("ANTHROPIC_API_KEY", ""),
		AnthropicBaseURL: getEnv("ANTHROPIC_BASE_URL", ""),
	}
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvFloat(key string, defaultValue float64) float64 {
	if value := os.Getenv(key); value != "" {
		if f, err := strconv.ParseFloat(value, 64); err == nil {
			return f
		}
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int64) int64 {
	if value := os.Getenv(key); value != "" {
		if i, err := strconv.ParseInt(value, 10, 64); err == nil {
			return i
		}
	}
	return defaultValue
}
