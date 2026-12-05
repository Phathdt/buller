package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/rs/zerolog"
)

// AgentClient handles HTTP communication with agent service
type AgentClient struct {
	baseURL    string
	httpClient *http.Client
	logger     zerolog.Logger
	retry      RetryConfig
}

// RetryConfig defines retry behavior for agent requests
type RetryConfig struct {
	MaxRetries     int
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
	Multiplier     float64
}

// DefaultRetryConfig returns sensible retry defaults
func DefaultRetryConfig() RetryConfig {
	return RetryConfig{
		MaxRetries:     5,
		InitialBackoff: 2 * time.Second,
		MaxBackoff:     30 * time.Second,
		Multiplier:     2.0,
	}
}

// NewAgentClient creates a new agent HTTP client
func NewAgentClient(baseURL string, timeout time.Duration, logger zerolog.Logger) *AgentClient {
	return &AgentClient{
		baseURL: baseURL,
		httpClient: &http.Client{
			Timeout: timeout,
		},
		logger: logger.With().Str("component", "agent_client").Logger(),
		retry:  DefaultRetryConfig(),
	}
}

// AgentRequest represents a message to send to the agent
type AgentRequest struct {
	Message string `json:"message"`
}

// AgentResponse represents the agent's response
type AgentResponse struct {
	Response   string     `json:"response"`
	ToolCalls  []ToolCall `json:"tool_calls"`
	StopReason string     `json:"stop_reason"`
	SessionID  string     `json:"session_id"`
}

// ToolCall represents a tool invocation during conversation
type ToolCall struct {
	Name  string                 `json:"name"`
	Input map[string]interface{} `json:"input"`
}

// AgentError represents an error response from agent service
type AgentError struct {
	Message    string `json:"error"`
	StopReason string `json:"stop_reason,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
}

func (e *AgentError) Error() string {
	return fmt.Sprintf("agent error: %s (stop_reason: %s)", e.Message, e.StopReason)
}

// SendMessage sends a message to the agent and returns the response
func (c *AgentClient) SendMessage(ctx context.Context, message string) (*AgentResponse, error) {
	req := AgentRequest{Message: message}

	var lastErr error
	backoff := c.retry.InitialBackoff

	for attempt := 0; attempt <= c.retry.MaxRetries; attempt++ {
		if attempt > 0 {
			c.logger.Info().
				Int("attempt", attempt).
				Dur("backoff", backoff).
				Msg("retrying agent request")

			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff):
			}

			// Exponential backoff
			backoff = time.Duration(float64(backoff) * c.retry.Multiplier)
			if backoff > c.retry.MaxBackoff {
				backoff = c.retry.MaxBackoff
			}
		}

		resp, err := c.doSendMessage(ctx, req)
		if err == nil {
			return resp, nil
		}

		lastErr = err
		c.logger.Warn().
			Err(err).
			Int("attempt", attempt).
			Msg("agent request failed")
	}

	return nil, fmt.Errorf("agent request failed after %d retries: %w", c.retry.MaxRetries, lastErr)
}

func (c *AgentClient) doSendMessage(ctx context.Context, req AgentRequest) (*AgentResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/message", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")

	c.logger.Debug().Str("message", req.Message).Msg("sending message to agent")

	httpResp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("send request: %w", err)
	}
	defer httpResp.Body.Close()

	respBody, err := io.ReadAll(httpResp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if httpResp.StatusCode != http.StatusOK {
		var agentErr AgentError
		if err := json.Unmarshal(respBody, &agentErr); err == nil {
			return nil, &agentErr
		}
		return nil, fmt.Errorf("agent returned status %d: %s", httpResp.StatusCode, string(respBody))
	}

	var resp AgentResponse
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}

	c.logger.Info().
		Str("session_id", resp.SessionID).
		Str("stop_reason", resp.StopReason).
		Int("tool_calls", len(resp.ToolCalls)).
		Msg("received agent response")

	return &resp, nil
}

// Health checks if the agent service is ready
func (c *AgentClient) Health(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, "GET", c.baseURL+"/health", nil)
	if err != nil {
		return fmt.Errorf("create health request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("health check failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("health check returned status %d: %s", resp.StatusCode, string(body))
	}

	c.logger.Debug().Msg("health check passed")
	return nil
}

// WaitForReady polls the health endpoint until ready or timeout
func (c *AgentClient) WaitForReady(ctx context.Context, timeout time.Duration) error {
	c.logger.Info().Dur("timeout", timeout).Msg("waiting for agent service to be ready")

	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if time.Now().After(deadline) {
				return fmt.Errorf("agent service not ready after %v", timeout)
			}

			if err := c.Health(ctx); err == nil {
				c.logger.Info().Msg("agent service is ready")
				return nil
			}
		}
	}
}
