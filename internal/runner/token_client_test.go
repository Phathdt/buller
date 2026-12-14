package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBuildEdgeEnvInjectsTokenAndURL(t *testing.T) {
	existing := map[string]string{"PATH": "/usr/bin", "CUSTOM": "1"}

	env := BuildEdgeEnv(existing, "tok", "http://edge-gateway:9090", AgentEnvOptions{Model: "claude-sonnet-5-5"})

	if got := env["EDGE_JWT"]; got != "tok" {
		t.Fatalf("EDGE_JWT = %q, want token", got)
	}
	if got := env["EDGE_URL"]; got != "http://edge-gateway:9090" {
		t.Fatalf("EDGE_URL = %q, want gateway URL", got)
	}
	if env["PATH"] != "/usr/bin" || env["CUSTOM"] != "1" {
		t.Fatalf("existing env vars were not preserved: %v", env)
	}

	// The input map must be copied, not mutated in place.
	if _, ok := existing["EDGE_JWT"]; ok {
		t.Fatal("BuildEdgeEnv mutated the caller's env map")
	}
}

func TestBuildEdgeEnvWithoutTokenStillSetsURL(t *testing.T) {
	env := BuildEdgeEnv(nil, "", "http://edge-gateway:9090", AgentEnvOptions{})

	if _, ok := env["EDGE_JWT"]; ok {
		t.Fatal("EDGE_JWT must be absent when no token was issued")
	}
	if env["EDGE_URL"] != "http://edge-gateway:9090" {
		t.Fatalf("EDGE_URL = %q, want gateway URL", env["EDGE_URL"])
	}
}

func TestBuildEdgeEnvNeverContainsProviderKeys(t *testing.T) {
	env := BuildEdgeEnv(map[string]string{"FOO": "bar"}, "tok", "http://edge-gateway:9090", AgentEnvOptions{})

	// Raw provider API keys must never be injected. The actual values of
	// ANTHROPIC_API_KEY / ANTHROPIC_AUTH_TOKEN in the container are always the
	// scoped EDGE_JWT, not a real provider secret. Verify that no value that
	// looks like a real Anthropic or OpenAI key is present.
	for k, v := range env {
		for _, prefix := range []string{"sk-ant-", "sk-proj-", "OPENAI_API_KEY"} {
			if strings.HasPrefix(v, prefix) {
				t.Fatalf("container env key %s contains what looks like a real provider key (prefix %s)", k, prefix)
			}
		}
	}
	// Keys that must be entirely absent (not even set to an empty value or JWT).
	for _, banned := range []string{
		"OPENAI_API_KEY",
		"AWS_SECRET_ACCESS_KEY",
		"EDGE_JWT_SECRET",
		"GITHUB_TOKEN",
		"BULLER_CHECKOUT_TOKEN",
	} {
		if _, ok := env[banned]; ok {
			t.Fatalf("container env must never contain %s", banned)
		}
	}
}

func TestTokenClientDisabledWithoutBaseURL(t *testing.T) {
	c := NewTokenClient("", "svc-token")

	if c.Enabled() {
		t.Fatal("client must be disabled with empty base URL")
	}

	// The HTTP server must not even be reachable: the client errors out before
	// making a request because it is disabled.
	_, err := c.IssueJobToken(context.Background(), 1)
	if err == nil {
		t.Fatal("expected error from disabled client")
	}
}

func TestTokenClientFetchesToken(t *testing.T) {
	sawAuth := ""
	sawPath := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("X-Service-Token")
		sawPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"token": "signed-token"})
	}))
	defer srv.Close()

	c := NewTokenClient(srv.URL, "svc-token")

	token, err := c.IssueJobToken(context.Background(), 42)
	if err != nil {
		t.Fatalf("IssueJobToken failed: %v", err)
	}
	if token != "signed-token" {
		t.Fatalf("token = %q, want signed-token", token)
	}
	if sawAuth != "svc-token" {
		t.Fatalf("X-Service-Token not sent, got %q", sawAuth)
	}
	if sawPath != "/api/jobs/42/token" {
		t.Fatalf("request path = %q, want /api/jobs/42/token", sawPath)
	}
}

func TestTokenClientRejectsNon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer srv.Close()

	c := NewTokenClient(srv.URL, "")
	if _, err := c.IssueJobToken(context.Background(), 7); err == nil {
		t.Fatal("expected error for 401 response")
	}
}

func TestTokenClientRejectsEmptyToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":""}`))
	}))
	defer srv.Close()

	c := NewTokenClient(srv.URL, "")
	if _, err := c.IssueJobToken(context.Background(), 7); err == nil {
		t.Fatal("expected error for empty token payload")
	}
	if !strings.Contains("", "unreachable") {
		_ = strings.Contains // keep import used when assertions are trimmed
	}
}

func TestBuildEdgeEnvInjectsNPMRegistry(t *testing.T) {
	env := BuildEdgeEnv(nil, "tok", "http://edge-gateway:9090", AgentEnvOptions{
		NPMRegistry: "http://edge-gateway:9090/npm/",
	})
	if got := env[npmRegistryEnvVar]; got != "http://edge-gateway:9090/npm/" {
		t.Fatalf("npm_config_registry = %q, want http://edge-gateway:9090/npm/", got)
	}
}

func TestBuildEdgeEnvWithoutNPMRegistry_OmitsVar(t *testing.T) {
	env := BuildEdgeEnv(nil, "tok", "http://edge-gateway:9090", AgentEnvOptions{})
	if _, ok := env[npmRegistryEnvVar]; ok {
		t.Fatal("npm_config_registry must be absent when NPMRegistry is empty")
	}
}

func TestBuildEdgeEnvInjectsGoProxyVars(t *testing.T) {
	env := BuildEdgeEnv(nil, "tok", "http://edge-gateway:9090", AgentEnvOptions{
		GoProxyURL:   "http://edge-gateway:9090/goproxy",
		GONoSumPaths: "github.com/your-org",
	})

	if got := env[goProxyEnvVar]; got != "http://edge-gateway:9090/goproxy,direct" {
		t.Fatalf("GOPROXY = %q, want http://edge-gateway:9090/goproxy,direct", got)
	}
	if got := env[goNoSumDBEnvVar]; got != "github.com/your-org" {
		t.Fatalf("GONOSUMDB = %q, want github.com/your-org", got)
	}
	if got := env[goPrivateEnvVar]; got != "github.com/your-org" {
		t.Fatalf("GOPRIVATE = %q, want github.com/your-org", got)
	}
}

func TestBuildEdgeEnvWithoutGoProxy_OmitsVars(t *testing.T) {
	env := BuildEdgeEnv(nil, "tok", "http://edge-gateway:9090", AgentEnvOptions{
		GONoSumPaths: "github.com/your-org", // set but GoProxyURL absent
	})
	if _, ok := env[goProxyEnvVar]; ok {
		t.Fatal("GOPROXY must be absent when GoProxyURL is empty")
	}
	if _, ok := env[goNoSumDBEnvVar]; ok {
		t.Fatal("GONOSUMDB must be absent when GoProxyURL is empty")
	}
}

func TestBuildEdgeEnvGoProxyWithoutPrivatePaths_OmitsSumDBVars(t *testing.T) {
	env := BuildEdgeEnv(nil, "tok", "http://edge-gateway:9090", AgentEnvOptions{
		GoProxyURL: "http://edge-gateway:9090/goproxy",
		// GONoSumPaths empty: GONOSUMDB/GOPRIVATE must not be injected.
	})
	if got := env[goProxyEnvVar]; got != "http://edge-gateway:9090/goproxy,direct" {
		t.Fatalf("GOPROXY = %q, want ,direct suffix", got)
	}
	if _, ok := env[goNoSumDBEnvVar]; ok {
		t.Fatal("GONOSUMDB must be absent when GONoSumPaths is empty")
	}
	if _, ok := env[goPrivateEnvVar]; ok {
		t.Fatal("GOPRIVATE must be absent when GONoSumPaths is empty")
	}
}

func TestBuildEdgeEnvInjectsGitProxyConfig(t *testing.T) {
	const edgeURL = "http://edge-gateway:9090"
	gitProxyURL := edgeURL + "/git/"

	env := BuildEdgeEnv(nil, "tok", edgeURL, AgentEnvOptions{
		GitProxyURL: gitProxyURL,
	})

	if got := env[gitConfigCountEnvVar]; got != "1" {
		t.Fatalf("GIT_CONFIG_COUNT = %q, want \"1\"", got)
	}
	wantKey := "url." + gitProxyURL + ".insteadOf"
	if got := env[gitConfigKey0EnvVar]; got != wantKey {
		t.Fatalf("GIT_CONFIG_KEY_0 = %q, want %q", got, wantKey)
	}
	if got := env[gitConfigValue0EnvVar]; got != "https://github.com/" {
		t.Fatalf("GIT_CONFIG_VALUE_0 = %q, want \"https://github.com/\"", got)
	}
}

func TestBuildEdgeEnvWithoutGitProxy_OmitsGitConfigVars(t *testing.T) {
	env := BuildEdgeEnv(nil, "tok", "http://edge-gateway:9090", AgentEnvOptions{})

	if _, ok := env[gitConfigCountEnvVar]; ok {
		t.Fatal("GIT_CONFIG_COUNT must be absent when GitProxyURL is empty")
	}
	if _, ok := env[gitConfigKey0EnvVar]; ok {
		t.Fatal("GIT_CONFIG_KEY_0 must be absent when GitProxyURL is empty")
	}
	if _, ok := env[gitConfigValue0EnvVar]; ok {
		t.Fatal("GIT_CONFIG_VALUE_0 must be absent when GitProxyURL is empty")
	}
}
