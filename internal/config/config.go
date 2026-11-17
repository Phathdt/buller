package config

import (
	"os"
)

// Config holds application configuration
type Config struct {
	DatabaseURL string
	Port        string
	RunnerName  string
}

// Load reads configuration from environment variables
func Load() *Config {
	return &Config{
		DatabaseURL: getEnv("DATABASE_URL", "postgres://buller:buller_password@localhost:5432/buller?sslmode=disable"),
		Port:        getEnv("PORT", "8080"),
		RunnerName:  getEnv("RUNNER_NAME", ""),
	}
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}
