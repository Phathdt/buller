// Package anthropic implements the Provider interface for Anthropic's API.
// It translates OpenAI-compatible /v1/chat/completions requests into the
// Anthropic /v1/messages format.
package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

const (
	defaultBaseURL       = "https://api.anthropic.com"
	upstreamMessagesPath = "/v1/messages"
	anthropicVersion     = "2023-06-01"
	defaultMaxTokens     = 4096
)

// openAIRequest is the incoming OpenAI-compatible request body shape.
type openAIRequest struct {
	Model       string          `json:"model"`
	Messages    []openAIMessage `json:"messages"`
	Stream      bool            `json:"stream"`
	MaxTokens   *int            `json:"max_tokens,omitempty"`
	Temperature *float64        `json:"temperature,omitempty"`
}

type openAIMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// anthropicRequest is the Anthropic /v1/messages request body shape.
type anthropicRequest struct {
	Model       string             `json:"model"`
	Messages    []anthropicMessage `json:"messages"`
	System      string             `json:"system,omitempty"`
	MaxTokens   int                `json:"max_tokens"`
	Stream      bool               `json:"stream"`
	Temperature *float64           `json:"temperature,omitempty"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Adapter implements providers.Provider for Anthropic's API.
type Adapter struct {
	baseURL string
}

// New creates an Adapter targeting the default Anthropic API endpoint.
func New() *Adapter {
	return &Adapter{baseURL: defaultBaseURL}
}

// NewWithBaseURL creates an Adapter with a custom base URL (useful for testing
// against a local stub instead of the live API).
func NewWithBaseURL(baseURL string) *Adapter {
	return &Adapter{baseURL: baseURL}
}

// Name returns "anthropic".
func (a *Adapter) Name() string { return "anthropic" }

// UpstreamURL returns the configured base URL.
func (a *Adapter) UpstreamURL() string { return a.baseURL }

// TranslateRequest converts an OpenAI-compatible request body into the
// Anthropic /v1/messages format. It:
//   - Validates the model starts with "claude-"
//   - Extracts any system role message into the top-level system field
//   - Ensures max_tokens is set (defaults to 4096 when absent)
//   - Maps remaining messages preserving role and content
func (a *Adapter) TranslateRequest(body []byte, model string) ([]byte, string, error) {
	if !strings.HasPrefix(model, "claude-") {
		return nil, "", fmt.Errorf("anthropic adapter: unsupported model %q (must start with claude-)", model)
	}

	var req openAIRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, "", fmt.Errorf("anthropic adapter: unmarshal request: %w", err)
	}

	var systemPrompt string
	var messages []anthropicMessage
	for _, m := range req.Messages {
		if m.Role == "system" {
			systemPrompt = m.Content
			continue
		}
		messages = append(messages, anthropicMessage{
			Role:    m.Role,
			Content: m.Content,
		})
	}

	maxTokens := defaultMaxTokens
	if req.MaxTokens != nil {
		maxTokens = *req.MaxTokens
	}

	ar := anthropicRequest{
		Model:       model,
		Messages:    messages,
		MaxTokens:   maxTokens,
		Stream:      req.Stream,
		Temperature: req.Temperature,
	}
	if systemPrompt != "" {
		ar.System = systemPrompt
	}

	translated, err := json.Marshal(ar)
	if err != nil {
		return nil, "", fmt.Errorf("anthropic adapter: marshal translated request: %w", err)
	}
	return translated, upstreamMessagesPath, nil
}

// BuildRequest constructs an authenticated HTTP request to the Anthropic API.
func (a *Adapter) BuildRequest(ctx context.Context, translatedBody []byte, path string, apiKey string) (*http.Request, error) {
	target := a.baseURL + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(translatedBody))
	if err != nil {
		return nil, fmt.Errorf("anthropic adapter: build request: %w", err)
	}
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", anthropicVersion)
	req.Header.Set("content-type", "application/json")
	req.ContentLength = int64(len(translatedBody))
	return req, nil
}
