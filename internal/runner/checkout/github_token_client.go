package checkout

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// tokenResponse is the JSON payload returned by GET /internal/github-token.
type tokenResponse struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

// GitHubTokenClient fetches a GitHub credential from the Edge Gateway's
// /internal/github-token endpoint. It is used by the runner to obtain a
// checkout PAT without storing the credential in the runner process environment.
type GitHubTokenClient struct {
	edgeURL      string
	serviceToken string
	httpClient   *http.Client
}

// NewGitHubTokenClient constructs a client that talks to the Edge Gateway at
// edgeURL. serviceToken is sent as the X-Service-Token header; it must match
// the EDGE_CP_TOKEN on the Edge Gateway.
func NewGitHubTokenClient(edgeURL, serviceToken string) *GitHubTokenClient {
	return &GitHubTokenClient{
		edgeURL:      strings.TrimRight(edgeURL, "/"),
		serviceToken: serviceToken,
		httpClient:   &http.Client{Timeout: 10 * time.Second},
	}
}

// FetchToken calls GET <edgeURL>/internal/github-token and returns the token
// string. It never logs the token value.
func (c *GitHubTokenClient) FetchToken(ctx context.Context) (string, error) {
	url := c.edgeURL + "/internal/github-token"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("github token client: build request: %w", err)
	}
	req.Header.Set("X-Service-Token", c.serviceToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("github token client: request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("github token client: unexpected status %d: %s", resp.StatusCode, body)
	}

	var payload tokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", fmt.Errorf("github token client: decode response: %w", err)
	}
	if payload.Token == "" {
		return "", fmt.Errorf("github token client: empty token in response")
	}
	return payload.Token, nil
}
