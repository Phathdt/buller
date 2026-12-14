package gateway_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/phathdt/buller/internal/auth"
	"github.com/phathdt/buller/internal/llm/gateway"
	"github.com/phathdt/buller/internal/llm/providers"
	"github.com/phathdt/buller/internal/llm/router"
	"github.com/phathdt/buller/internal/llm/usage"
	"github.com/phathdt/buller/internal/security"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// --- test doubles ---

type stubKeyStore struct {
	keys map[string]string
}

func (s *stubKeyStore) Get(alias string) (string, error) {
	if v, ok := s.keys[alias]; ok && v != "" {
		return v, nil
	}
	return "", fmt.Errorf("key not found: %s", alias)
}

type stubProvider struct {
	name        string
	upstreamURL string
	server      *httptest.Server
}

func (p *stubProvider) Name() string        { return p.name }
func (p *stubProvider) UpstreamURL() string { return p.upstreamURL }

func (p *stubProvider) TranslateRequest(body []byte, model string) ([]byte, string, error) {
	return body, "/v1/messages", nil
}

func (p *stubProvider) BuildRequest(ctx context.Context, translatedBody []byte, path string, apiKey string) (*http.Request, error) {
	target := p.upstreamURL + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, io.NopCloser(strings.NewReader(string(translatedBody))))
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("content-type", "application/json")
	req.ContentLength = int64(len(translatedBody))
	return req, nil
}

type stubRecorder struct {
	records []usage.UsageRecord
}

func (r *stubRecorder) Record(rec usage.UsageRecord) {
	r.records = append(r.records, rec)
}

// --- helpers ---

func makeClaims(providers []string) *auth.ExecutionClaims {
	return &auth.ExecutionClaims{
		OrgID:            "org-1",
		JobID:            "job-1",
		AllowedProviders: providers,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        "jti-test",
			Audience:  jwt.ClaimStrings{auth.EdgeAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}
}

func requestWithClaims(t *testing.T, body string, claims *auth.ExecutionClaims) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if claims != nil {
		ctx := context.WithValue(r.Context(), auth.ClaimsContextKey, claims)
		r = r.WithContext(ctx)
	}
	return r
}

func buildGateway(t *testing.T, upstream *httptest.Server, rec usage.Recorder) *gateway.LLMGateway {
	t.Helper()
	return buildGatewaySecured(t, upstream, rec, nil, nil)
}

// buildGatewaySecured builds a gateway with an optional SSRF guard and audit
// logger so tests can exercise the security hooks.
func buildGatewaySecured(t *testing.T, upstream *httptest.Server, rec usage.Recorder, ssrf *security.SSRFGuard, auditor security.AuditLogger) *gateway.LLMGateway {
	t.Helper()
	r := router.New()
	ks := &stubKeyStore{keys: map[string]string{"anthropic": "sk-test"}}
	prov := &stubProvider{name: "anthropic", upstreamURL: upstream.URL}
	provs := map[string]providers.Provider{"anthropic": prov}
	return gateway.New(r, ks, provs, rec, ssrf, auditor, zerolog.Nop())
}

// --- tests ---

func TestGateway_NoClaims_Returns401(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	gw := buildGateway(t, upstream, usage.NewInMemoryRecorder())
	body := `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`
	r := requestWithClaims(t, body, nil) // no claims
	w := httptest.NewRecorder()

	gw.ServeHTTP(w, r)
	require.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestGateway_UnknownModel_Returns400(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer upstream.Close()

	gw := buildGateway(t, upstream, usage.NewInMemoryRecorder())
	body := `{"model":"gpt-99","messages":[]}`
	r := requestWithClaims(t, body, makeClaims([]string{"anthropic"}))
	w := httptest.NewRecorder()

	gw.ServeHTTP(w, r)
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Contains(t, w.Body.String(), "unknown model")
}

func TestGateway_DisallowedProvider_Returns403(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer upstream.Close()

	gw := buildGateway(t, upstream, usage.NewInMemoryRecorder())
	body := `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`
	r := requestWithClaims(t, body, makeClaims([]string{"openai"})) // anthropic not allowed
	w := httptest.NewRecorder()

	gw.ServeHTTP(w, r)
	require.Equal(t, http.StatusForbidden, w.Code)
	require.Contains(t, w.Body.String(), "provider not allowed")
}

func TestGateway_UsageRecorded(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"msg-1","type":"message"}`))
	}))
	defer upstream.Close()

	rec := &stubRecorder{}
	gw := buildGateway(t, upstream, rec)

	body := `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`
	r := requestWithClaims(t, body, makeClaims([]string{"anthropic"}))
	w := httptest.NewRecorder()

	gw.ServeHTTP(w, r)
	require.Equal(t, http.StatusOK, w.Code)
	require.Len(t, rec.records, 1)
	require.Equal(t, "anthropic", rec.records[0].Provider)
	require.Equal(t, "claude-sonnet-5-5", rec.records[0].Model)
	require.Equal(t, "org-1", rec.records[0].OrgID)
	require.Equal(t, "job-1", rec.records[0].JobID)
	require.Equal(t, http.StatusOK, rec.records[0].StatusCode)
	require.Greater(t, rec.records[0].LatencyMs, int64(-1))
}

func TestGateway_TokensExtracted_NonStreaming(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"msg-1","type":"message","usage":{"input_tokens":42,"output_tokens":17,"cache_creation_input_tokens":5,"cache_read_input_tokens":3}}`))
	}))
	defer upstream.Close()

	rec := &stubRecorder{}
	ssrf := &security.SSRFGuard{AllowLocalhost: true}
	gw := buildGatewaySecured(t, upstream, rec, ssrf, nil)

	body := `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`
	r := requestWithClaims(t, body, makeClaims([]string{"anthropic"}))
	w := httptest.NewRecorder()

	gw.ServeHTTP(w, r)
	require.Equal(t, http.StatusOK, w.Code)
	require.Len(t, rec.records, 1)
	got := rec.records[0]
	require.Equal(t, 42, got.InputTokens)
	require.Equal(t, 17, got.OutputTokens)
	require.Equal(t, 5, got.CacheWriteTokens)
	require.Equal(t, 3, got.CacheReadTokens)
	require.Greater(t, got.CostUSD, 0.0)
}

func TestGateway_ContextCancelled_GatewayReturns(t *testing.T) {
	// started fires when the upstream handler is running, so we know the
	// proxy has actually initiated the upstream call before we cancel.
	started := make(chan struct{}, 1)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		// Simulate a slow upstream by blocking until either the request context
		// is cancelled (proxy abandoned the connection) or a safety timeout.
		select {
		case <-r.Context().Done():
		case <-time.After(500 * time.Millisecond):
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	// CloseClientConnections ensures blocked handler goroutines have their
	// contexts cancelled before Close() waits for them to drain.
	t.Cleanup(func() {
		upstream.CloseClientConnections()
		upstream.Close()
	})

	rec := &stubRecorder{}
	gw := buildGateway(t, upstream, rec)

	body := `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	claims := makeClaims([]string{"anthropic"})
	ctx = context.WithValue(ctx, auth.ClaimsContextKey, claims)
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(ctx)
	w := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		defer close(done)
		gw.ServeHTTP(w, r)
	}()

	// Wait for upstream to receive the request, then cancel the client context.
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream never received the request")
	}
	cancel()

	select {
	case <-done:
		// gateway returned after context was cancelled — correct behaviour
	case <-time.After(5 * time.Second):
		t.Fatal("gateway did not return after context cancellation")
	}
}

func TestGateway_MissingModelField_Returns400(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer upstream.Close()

	gw := buildGateway(t, upstream, usage.NewInMemoryRecorder())
	body := `{"messages":[{"role":"user","content":"hi"}]}`
	r := requestWithClaims(t, body, makeClaims([]string{"anthropic"}))
	w := httptest.NewRecorder()

	gw.ServeHTTP(w, r)
	require.Equal(t, http.StatusBadRequest, w.Code)
}

// Verify JSON response body is valid JSON.
func TestGateway_ErrorBodyIsJSON(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer upstream.Close()

	gw := buildGateway(t, upstream, usage.NewInMemoryRecorder())
	r := requestWithClaims(t, `{}`, nil)
	w := httptest.NewRecorder()

	gw.ServeHTTP(w, r)
	var out map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	require.Contains(t, out, "error")
}

// upstream := httptest server binds 127.0.0.1, so a strict SSRFGuard must
// block the proxied request entirely.
func TestGateway_SSRFBlocked_UpstreamNotCalled(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("upstream must not be called when the SSRF guard blocks the request")
	}))
	defer upstream.Close()

	auditor := security.NewInMemoryAuditLog()
	ssrf := &security.SSRFGuard{}
	gw := buildGatewaySecured(t, upstream, usage.NewInMemoryRecorder(), ssrf, auditor)

	body := `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`
	r := requestWithClaims(t, body, makeClaims([]string{"anthropic"}))
	w := httptest.NewRecorder()

	gw.ServeHTTP(w, r)
	require.Equal(t, http.StatusForbidden, w.Code)
	require.Contains(t, w.Body.String(), "upstream not allowed")

	events := auditor.Events()
	require.Len(t, events, 1)
	require.True(t, events[0].Blocked)
	require.Equal(t, "ssrf_blocked", events[0].BlockReason)
	require.Equal(t, "llm", events[0].RequestType)
}

// With AllowLocalhost (dev/test flag) the loopback upstream is permitted and
// the audit trail records a successful, unblocked event.
func TestGateway_AllowLocalhost_ProxiesAndAudits(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg-2"}`))
	}))
	defer upstream.Close()

	auditor := security.NewInMemoryAuditLog()
	ssrf := &security.SSRFGuard{AllowLocalhost: true}
	gw := buildGatewaySecured(t, upstream, usage.NewInMemoryRecorder(), ssrf, auditor)

	body := `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`
	r := requestWithClaims(t, body, makeClaims([]string{"anthropic"}))
	w := httptest.NewRecorder()

	gw.ServeHTTP(w, r)
	require.Equal(t, http.StatusOK, w.Code)

	events := auditor.Events()
	require.Len(t, events, 1)
	require.False(t, events[0].Blocked)
	require.Equal(t, "anthropic", events[0].Provider)
	require.Equal(t, "job-1", events[0].JobID)
	require.Equal(t, http.StatusOK, events[0].StatusCode)
	require.NotEmpty(t, events[0].TraceID)

	// Every proxied response carries the generated trace id.
	require.NotEmpty(t, w.Header().Get("X-Trace-ID"))
}

func TestGateway_AuditEventNeverCarriesAPIKey(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer upstream.Close()

	auditor := security.NewInMemoryAuditLog()
	ssrf := &security.SSRFGuard{AllowLocalhost: true}
	gw := buildGatewaySecured(t, upstream, usage.NewInMemoryRecorder(), ssrf, auditor)

	body := `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`
	r := requestWithClaims(t, body, makeClaims([]string{"anthropic"}))
	w := httptest.NewRecorder()

	gw.ServeHTTP(w, r)

	events := auditor.Events()
	require.NotEmpty(t, events)
	for _, ev := range events {
		// No audit field may carry the upstream API key or request body.
		require.NotContains(t, ev.Provider, "sk-test")
		require.NotContains(t, ev.Model, "sk-test")
		require.NotContains(t, ev.TraceID, "sk-test")
		require.NotContains(t, ev.JobID, "sk-test")
		require.Equal(t, "claude-sonnet-5-5", ev.Model)
	}
}
