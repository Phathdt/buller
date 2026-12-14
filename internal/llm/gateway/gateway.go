// Package gateway implements the LLM gateway handler for POST /v1/chat/completions.
// It validates execution claims, enforces allowed_providers, resolves API keys,
// translates requests to upstream format, and proxies via httputil.ReverseProxy.
// Streaming (SSE) works because the handler is mounted via the Fiber adaptor,
// which uses fasthttpadaptor under the hood — fasthttpadaptor detects Flush() calls
// and switches to SetBodyStreamWriter, forwarding chunks directly to the client.
package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/phathdt/buller/internal/auth"
	"github.com/phathdt/buller/internal/llm/keys"
	"github.com/phathdt/buller/internal/llm/pricing"
	"github.com/phathdt/buller/internal/llm/providers"
	"github.com/phathdt/buller/internal/llm/router"
	"github.com/phathdt/buller/internal/llm/usage"
	"github.com/phathdt/buller/internal/security"
	"github.com/rs/zerolog"
)

// LLMGateway implements http.Handler for POST /v1/chat/completions.
type LLMGateway struct {
	router    *router.ModelRouter
	keyStore  keys.KeyStore
	providers map[string]providers.Provider
	recorder  usage.Recorder
	ssrf      *security.SSRFGuard
	auditor   security.AuditLogger
	logger    zerolog.Logger
}

// New creates an LLMGateway.
func New(
	r *router.ModelRouter,
	ks keys.KeyStore,
	provs map[string]providers.Provider,
	rec usage.Recorder,
	ssrf *security.SSRFGuard,
	auditor security.AuditLogger,
	logger zerolog.Logger,
) *LLMGateway {
	return &LLMGateway{
		router:    r,
		keyStore:  ks,
		providers: provs,
		recorder:  rec,
		ssrf:      ssrf,
		auditor:   auditor,
		logger:    logger,
	}
}

// ServeHTTP handles POST /v1/chat/completions.
// Flow:
//  1. Extract ExecutionClaims from r.Context() — set by auth middleware via fasthttp user value.
//  2. Parse "model" field from request body.
//  3. Resolve model alias to provider + upstream model name.
//  4. Enforce claims.AllowedProviders contains the resolved provider.
//  5. Retrieve API key from KeyStore.
//  6. Translate request body to upstream format via Provider.TranslateRequest.
//  7. Pre-build upstream request to get URL + headers for the Director.
//  8. SSRF check: validate the upstream URL before proxying.
//  9. Proxy via httputil.ReverseProxy (handles SSE / chunked transfer natively).
//  10. Record usage metadata and emit audit event.
func (g *LLMGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	traceID := uuid.New().String()
	w.Header().Set("X-Trace-ID", traceID)

	// 1. Claims are stored in the fasthttp RequestCtx user values by the Fiber
	// auth middleware using ClaimsContextKey. The fasthttpadaptor passes the
	// RequestCtx directly as r.Context(), so Value() finds them.
	claims, ok := r.Context().Value(auth.ClaimsContextKey).(*auth.ExecutionClaims)
	if !ok || claims == nil {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	// 2. Read and buffer body — required because we translate it before proxying.
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	_ = r.Body.Close()

	var reqModel struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &reqModel); err != nil || reqModel.Model == "" {
		writeJSONError(w, http.StatusBadRequest, "missing or invalid model field")
		return
	}

	// 3. Resolve route.
	route, err := g.router.Resolve(reqModel.Model)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "unknown model: "+reqModel.Model)
		return
	}

	// 4. Enforce allowed_providers.
	if !slices.Contains(claims.AllowedProviders, route.Provider) {
		writeJSONError(w, http.StatusForbidden, "provider not allowed")
		return
	}

	// 5. Retrieve API key.
	apiKey, err := g.keyStore.Get(route.Provider)
	if err != nil {
		g.logger.Error().Err(err).Str("provider", route.Provider).Msg("API key resolution failed")
		writeJSONError(w, http.StatusInternalServerError, "provider key not available")
		return
	}

	// 6. Get provider adapter.
	prov, ok := g.providers[route.Provider]
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "provider not configured")
		return
	}

	// 7. Translate request body to upstream format.
	translatedBody, upstreamPath, err := prov.TranslateRequest(body, route.Model)
	if err != nil {
		g.logger.Error().Err(err).Msg("request translation failed")
		writeJSONError(w, http.StatusBadRequest, "request translation failed")
		return
	}

	// Pre-build reference request to validate and extract upstream URL + headers.
	refReq, err := prov.BuildRequest(r.Context(), translatedBody, upstreamPath, apiKey)
	if err != nil {
		g.logger.Error().Err(err).Msg("failed to build upstream request")
		writeJSONError(w, http.StatusInternalServerError, "failed to prepare upstream request")
		return
	}

	upstreamURL := &url.URL{
		Scheme: refReq.URL.Scheme,
		Host:   refReq.URL.Host,
	}
	upstreamHeaders := refReq.Header.Clone()
	upstreamFullPath := refReq.URL.Path

	// 8. SSRF check: reject requests whose upstream resolves to a blocked address.
	if g.ssrf != nil {
		if err := g.ssrf.Check(upstreamURL); err != nil {
			g.logger.Warn().Err(err).Str("trace_id", traceID).Msg("SSRF check blocked upstream URL")
			g.emitAuditEvent(traceID, claims, route.Provider, route.Model, http.StatusForbidden,
				time.Since(start).Milliseconds(), true, "ssrf_blocked")
			writeJSONError(w, http.StatusForbidden, "upstream not allowed")
			return
		}
	}

	// Replace request body with translated bytes.
	r.Body = io.NopCloser(bytes.NewReader(translatedBody))
	r.ContentLength = int64(len(translatedBody))

	// 9. Build ReverseProxy with Director that rewrites the request for the upstream.
	proxy := &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = upstreamURL.Scheme
			req.URL.Host = upstreamURL.Host
			req.URL.Path = upstreamFullPath
			req.Host = upstreamURL.Host
			// Replace headers wholesale: removes the original Authorization JWT
			// and sets provider-specific auth (x-api-key, anthropic-version, etc.).
			req.Header = upstreamHeaders.Clone()
		},
		ErrorHandler: func(rw http.ResponseWriter, req *http.Request, err error) {
			if req.Context().Err() != nil {
				// Client disconnected — not an error we need to log.
				return
			}
			g.logger.Error().Err(err).Msg("proxy upstream error")
			writeJSONError(rw, http.StatusBadGateway, "upstream request failed")
		},
	}

	// Wrap w to capture the status code and extract token usage from the
	// proxied response body.
	rw := newBodyTee(w)
	proxy.ServeHTTP(rw, r)

	latencyMs := time.Since(start).Milliseconds()

	// 10. Record usage (tokens + computed cost) and emit audit event.
	in, out, cacheW, cacheR := rw.Tokens()
	var costUSD float64
	if p, ok := pricing.PriceForModel(route.Model); ok {
		costUSD = pricing.Calculate(p, in, out, cacheW, cacheR)
	}
	g.recorder.Record(usage.UsageRecord{
		Provider:         route.Provider,
		Model:            route.Model,
		InputTokens:      in,
		OutputTokens:     out,
		CacheWriteTokens: cacheW,
		CacheReadTokens:  cacheR,
		CostUSD:          costUSD,
		LatencyMs:        latencyMs,
		StatusCode:       rw.StatusCode(),
		JobID:            claims.JobID,
		OrgID:            claims.OrgID,
	})
	g.emitAuditEvent(traceID, claims, route.Provider, route.Model, rw.StatusCode(), latencyMs, false, "")
}

// emitAuditEvent writes a structured audit entry for this request. It never
// includes JWT values, API keys, or raw request/response bodies.
func (g *LLMGateway) emitAuditEvent(traceID string, claims *auth.ExecutionClaims, provider, model string, statusCode int, latencyMs int64, blocked bool, reason string) {
	if g.auditor == nil {
		return
	}
	g.auditor.Log(security.AuditEvent{
		TraceID:     traceID,
		JobID:       claims.JobID,
		OrgID:       claims.OrgID,
		Provider:    provider,
		Model:       model,
		RequestType: "llm",
		StatusCode:  statusCode,
		LatencyMs:   latencyMs,
		Blocked:     blocked,
		BlockReason: reason,
	})
}

// statusCapture is removed: bodyTee (body_tee.go) captures the status code,
// forwards Flush for SSE, and additionally extracts token usage.

func writeJSONError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(`{"error":"` + msg + `"}`))
}
