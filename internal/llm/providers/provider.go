// Package providers defines the interface that all LLM provider adapters must satisfy.
package providers

import (
	"context"
	"net/http"
)

// Provider adapts incoming OpenAI-compatible requests to a specific upstream LLM provider.
type Provider interface {
	// Name returns the provider alias, e.g. "anthropic".
	Name() string
	// UpstreamURL returns the base URL for this provider, e.g. "https://api.anthropic.com".
	UpstreamURL() string
	// TranslateRequest converts an OpenAI-compatible request body to the upstream
	// provider format. It returns the translated body, the upstream path, and any error.
	TranslateRequest(body []byte, model string) (translatedBody []byte, upstreamPath string, err error)
	// BuildRequest constructs the upstream *http.Request with correct URL, headers,
	// and body. The credential parameter is the provider API key.
	BuildRequest(ctx context.Context, translatedBody []byte, upstreamPath string, apiKey string) (*http.Request, error)
}
