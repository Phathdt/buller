package gateway_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/phathdt/buller/internal/auth"
	"github.com/phathdt/buller/internal/llm/usage"
	"github.com/phathdt/buller/internal/security"
	"github.com/stretchr/testify/require"
)

// requestMessages builds a test request for POST /v1/messages.
func requestMessages(t *testing.T, body string, claims *auth.ExecutionClaims) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if claims != nil {
		ctx := context.WithValue(r.Context(), auth.ClaimsContextKey, claims)
		r = r.WithContext(ctx)
	}
	return r
}

func TestServeMessages_NoClaims_Returns401(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	gw := buildGateway(t, upstream, usage.NewInMemoryRecorder())
	body := `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`
	r := requestMessages(t, body, nil)
	w := httptest.NewRecorder()

	gw.ServeMessages(w, r)
	require.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestServeMessages_DisallowedProvider_Returns403(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer upstream.Close()

	gw := buildGateway(t, upstream, usage.NewInMemoryRecorder())
	body := `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`
	r := requestMessages(t, body, makeClaims([]string{"openai"}))
	w := httptest.NewRecorder()

	gw.ServeMessages(w, r)
	require.Equal(t, http.StatusForbidden, w.Code)
}

// TestServeMessages_PassthroughBodyUnchanged verifies that the upstream
// receives the original request fields (system, messages) exactly as sent.
// Only the model alias is rewritten to the resolved upstream name.
func TestServeMessages_PassthroughBodyUnchanged(t *testing.T) {
	var gotBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var err error
		gotBody, err = io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("upstream: read body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"msg-pass"}`))
	}))
	defer upstream.Close()

	ssrf := &security.SSRFGuard{AllowLocalhost: true}
	gw := buildGatewaySecured(t, upstream, usage.NewInMemoryRecorder(), ssrf, nil)

	// Include fields beyond model+messages to confirm passthrough preserves them.
	body := `{"model":"claude-sonnet-5-5","system":"You are a helpful assistant","messages":[{"role":"user","content":"hello"}],"stream":false,"max_tokens":512}`
	r := requestMessages(t, body, makeClaims([]string{"anthropic"}))
	w := httptest.NewRecorder()

	gw.ServeMessages(w, r)
	require.Equal(t, http.StatusOK, w.Code)

	var sent map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(gotBody, &sent))

	// model is rewritten to the upstream canonical name (unchanged alias here)
	require.Equal(t, `"claude-sonnet-5-5"`, string(sent["model"]))
	// system prompt is preserved verbatim
	require.Equal(t, `"You are a helpful assistant"`, string(sent["system"]))
	// max_tokens preserved
	require.Equal(t, `512`, string(sent["max_tokens"]))
}

func TestServeMessages_UsageRecorded(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"msg-usage"}`))
	}))
	defer upstream.Close()

	rec := &stubRecorder{}
	ssrf := &security.SSRFGuard{AllowLocalhost: true}
	gw := buildGatewaySecured(t, upstream, rec, ssrf, nil)

	body := `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`
	r := requestMessages(t, body, makeClaims([]string{"anthropic"}))
	w := httptest.NewRecorder()

	gw.ServeMessages(w, r)
	require.Equal(t, http.StatusOK, w.Code)
	require.Len(t, rec.records, 1)
	require.Equal(t, "anthropic", rec.records[0].Provider)
	require.Equal(t, "claude-sonnet-5-5", rec.records[0].Model)
	require.Equal(t, "org-1", rec.records[0].OrgID)
	require.Equal(t, "job-1", rec.records[0].JobID)
}

func TestServeMessages_TokensExtracted_Streaming(t *testing.T) {
	sseBody := "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":100,\"cache_creation_input_tokens\":10,\"cache_read_input_tokens\":2}}}\n" +
		"\n" +
		"data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello\"}}\n" +
		"\n" +
		"data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":50}}\n" +
		"\n" +
		"data: [DONE]\n"

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(sseBody))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}))
	defer upstream.Close()

	rec := &stubRecorder{}
	ssrf := &security.SSRFGuard{AllowLocalhost: true}
	gw := buildGatewaySecured(t, upstream, rec, ssrf, nil)

	body := `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`
	r := requestMessages(t, body, makeClaims([]string{"anthropic"}))
	w := httptest.NewRecorder()

	gw.ServeMessages(w, r)
	require.Equal(t, http.StatusOK, w.Code)

	// All SSE lines must be forwarded to the client.
	require.Equal(t, sseBody, w.Body.String())

	require.Len(t, rec.records, 1)
	got := rec.records[0]
	require.Equal(t, 100, got.InputTokens)
	require.Equal(t, 50, got.OutputTokens)
	require.Equal(t, 10, got.CacheWriteTokens)
	require.Equal(t, 2, got.CacheReadTokens)
	require.Greater(t, got.CostUSD, 0.0)
}

func TestServeMessages_SSRFBlocked(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("upstream must not be called when SSRF guard blocks the request")
	}))
	defer upstream.Close()

	ssrf := &security.SSRFGuard{} // AllowLocalhost=false → blocks 127.0.0.1
	auditor := security.NewInMemoryAuditLog()
	gw := buildGatewaySecured(t, upstream, usage.NewInMemoryRecorder(), ssrf, auditor)

	body := `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`
	r := requestMessages(t, body, makeClaims([]string{"anthropic"}))
	w := httptest.NewRecorder()

	gw.ServeMessages(w, r)
	require.Equal(t, http.StatusForbidden, w.Code)

	events := auditor.Events()
	require.Len(t, events, 1)
	require.True(t, events[0].Blocked)
	require.Equal(t, "ssrf_blocked", events[0].BlockReason)
}
