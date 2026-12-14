// Package keys resolves provider API keys for the edge LLM gateway.
// API keys live only in the Edge Gateway environment; job containers never see them.
package keys

import (
	"fmt"
	"os"
)

// KeyStore resolves provider API keys by provider alias.
// Epic 4 replaces EnvKeyStore with a vault-backed implementation.
type KeyStore interface {
	Get(providerAlias string) (string, error)
}

// envVarMap maps provider aliases to the environment variables that hold their keys.
var envVarMap = map[string]string{
	"anthropic": "ANTHROPIC_API_KEY",
	"openai":    "OPENAI_API_KEY",
}

// EnvKeyStore reads provider keys from environment variables.
type EnvKeyStore struct{}

// NewEnvKeyStore creates an EnvKeyStore.
func NewEnvKeyStore() *EnvKeyStore {
	return &EnvKeyStore{}
}

// Get returns the API key for the given provider alias.
// It returns an error when the alias is unknown or the key is unset.
func (s *EnvKeyStore) Get(providerAlias string) (string, error) {
	envVar, ok := envVarMap[providerAlias]
	if !ok {
		return "", fmt.Errorf("keys: unknown provider %q", providerAlias)
	}

	value := os.Getenv(envVar)
	if value == "" {
		return "", fmt.Errorf("keys: provider %q has no API key; set %s", providerAlias, envVar)
	}
	return value, nil
}
