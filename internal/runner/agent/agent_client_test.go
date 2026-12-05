package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAgentClient_SendMessage(t *testing.T) {
	logger := zerolog.Nop()

	t.Run("Success", func(t *testing.T) {
		// Create test server
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/message", r.URL.Path)
			assert.Equal(t, "POST", r.Method)
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

			// Parse request
			var req AgentRequest
			err := json.NewDecoder(r.Body).Decode(&req)
			require.NoError(t, err)
			assert.Equal(t, "test message", req.Message)

			// Send response
			resp := AgentResponse{
				Response:   "Agent response",
				SessionID:  "session-123",
				StopReason: "end_turn",
				ToolCalls:  []ToolCall{},
			}
			json.NewEncoder(w).Encode(resp)
		}))
		defer server.Close()

		client := NewAgentClient(server.URL, 30*time.Second, logger)
		resp, err := client.SendMessage(context.Background(), "test message")

		require.NoError(t, err)
		assert.Equal(t, "Agent response", resp.Response)
		assert.Equal(t, "session-123", resp.SessionID)
		assert.Equal(t, "end_turn", resp.StopReason)
	})

	t.Run("ServerError", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(AgentError{
				Message:    "internal error",
				StopReason: "error",
			})
		}))
		defer server.Close()

		client := NewAgentClient(server.URL, 30*time.Second, logger)
		_, err := client.SendMessage(context.Background(), "test")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "agent error")
	})

	t.Run("Timeout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(2 * time.Second)
		}))
		defer server.Close()

		client := NewAgentClient(server.URL, 100*time.Millisecond, logger)
		client.retry.MaxRetries = 0 // Disable retries for faster test

		_, err := client.SendMessage(context.Background(), "test")
		require.Error(t, err)
	})

	t.Run("RetrySuccess", func(t *testing.T) {
		attempts := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts++
			if attempts < 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}

			resp := AgentResponse{
				Response:   "Success after retry",
				SessionID:  "session-456",
				StopReason: "end_turn",
			}
			json.NewEncoder(w).Encode(resp)
		}))
		defer server.Close()

		client := NewAgentClient(server.URL, 30*time.Second, logger)
		client.retry.MaxRetries = 3
		client.retry.InitialBackoff = 10 * time.Millisecond
		client.retry.MaxBackoff = 50 * time.Millisecond

		resp, err := client.SendMessage(context.Background(), "test")
		require.NoError(t, err)
		assert.Equal(t, "Success after retry", resp.Response)
		assert.Equal(t, 2, attempts)
	})
}

func TestAgentClient_Health(t *testing.T) {
	logger := zerolog.Nop()

	t.Run("Healthy", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/health", r.URL.Path)
			assert.Equal(t, "GET", r.Method)
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		client := NewAgentClient(server.URL, 30*time.Second, logger)
		err := client.Health(context.Background())
		assert.NoError(t, err)
	})

	t.Run("Unhealthy", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer server.Close()

		client := NewAgentClient(server.URL, 30*time.Second, logger)
		err := client.Health(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "503")
	})
}

func TestAgentClient_WaitForReady(t *testing.T) {
	logger := zerolog.Nop()

	t.Run("ReadyImmediately", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		client := NewAgentClient(server.URL, 30*time.Second, logger)
		err := client.WaitForReady(context.Background(), 5*time.Second)
		assert.NoError(t, err)
	})

	t.Run("ReadyAfterDelay", func(t *testing.T) {
		ready := false
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !ready {
				w.WriteHeader(http.StatusServiceUnavailable)
				ready = true
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		client := NewAgentClient(server.URL, 30*time.Second, logger)
		err := client.WaitForReady(context.Background(), 10*time.Second)
		assert.NoError(t, err)
	})

	t.Run("Timeout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer server.Close()

		client := NewAgentClient(server.URL, 30*time.Second, logger)
		err := client.WaitForReady(context.Background(), 500*time.Millisecond)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not ready")
	})
}
