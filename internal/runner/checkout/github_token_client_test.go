package checkout

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGitHubTokenClient_HappyPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		require.Equal(t, "/internal/github-token", r.URL.Path)
		require.Equal(t, "test-svc-token", r.Header.Get("X-Service-Token"))

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"token":      "ghp_runner_token",
			"expires_at": "0001-01-01T00:00:00Z",
		})
	}))
	t.Cleanup(srv.Close)

	c := NewGitHubTokenClient(srv.URL, "test-svc-token")
	tok, err := c.FetchToken(context.Background())
	require.NoError(t, err)
	require.Equal(t, "ghp_runner_token", tok)
}

func TestGitHubTokenClient_401Unauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	t.Cleanup(srv.Close)

	c := NewGitHubTokenClient(srv.URL, "wrong-token")
	_, err := c.FetchToken(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "401")
}

func TestGitHubTokenClient_404Disabled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	c := NewGitHubTokenClient(srv.URL, "some-token")
	_, err := c.FetchToken(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "404")
}

func TestGitHubTokenClient_EmptyTokenInResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"token":      "",
			"expires_at": "0001-01-01T00:00:00Z",
		})
	}))
	t.Cleanup(srv.Close)

	c := NewGitHubTokenClient(srv.URL, "tok")
	_, err := c.FetchToken(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "empty token")
}

func TestGitHubTokenClient_ConnectionError(t *testing.T) {
	// Point at a port where nothing listens.
	c := NewGitHubTokenClient("http://127.0.0.1:1", "tok")
	_, err := c.FetchToken(context.Background())
	require.Error(t, err)
}

func TestGitHubTokenClient_TrailingSlashInURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/internal/github-token", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"token":      "ghp_ok",
			"expires_at": "0001-01-01T00:00:00Z",
		})
	}))
	t.Cleanup(srv.Close)

	// URL has a trailing slash — client must normalize it.
	c := NewGitHubTokenClient(srv.URL+"/", "tok")
	tok, err := c.FetchToken(context.Background())
	require.NoError(t, err)
	require.Equal(t, "ghp_ok", tok)
}
