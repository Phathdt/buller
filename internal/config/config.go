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
