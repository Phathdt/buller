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
	"github.com/phathdt/buller/internal/llm/pricing"
	"github.com/phathdt/buller/internal/llm/usage"
)

// messagesPath is the native Anthropic endpoint proxied by ServeMessages.
const messagesPath = "/v1/messages"

// ServeMessages handles POST /v1/messages — the native Anthropic endpoint.
// The agent SDK inside a job container targets the Edge Gateway as its
// ANTHROPIC_BASE_URL and posts Anthropic-format requests here. Unlike
// ServeHTTP (which translates OpenAI-compatible requests), this handler is a
// passthrough proxy: it verifies execution claims, enforces the model route
// and allowed_providers, rewrites the model alias to the upstream model
// name, swaps the caller's JWT for the real provider key, and forwards the
// body otherwise unchanged. Responses (including SSE streams) are proxied
// back verbatim.
func (g *LLMGateway) ServeMessages(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	traceID := uuid.New().String()
	w.Header().Set("X-Trace-ID", traceID)

	claims, ok := r.Context().Value(auth.ClaimsContextKey).(*auth.ExecutionClaims)
	if !ok || claims == nil {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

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

	route, err := g.router.Resolve(reqModel.Model)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "unknown model: "+reqModel.Model)
		return
	}

	if !slices.Contains(claims.AllowedProviders, route.Provider) {
		writeJSONError(w, http.StatusForbidden, "provider not allowed")
		return
	}

	prov, ok := g.providers[route.Provider]
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "provider not configured")
		return
	}

	apiKey, err := g.keyStore.Get(route.Provider)
	if err != nil {
		g.logger.Error().Err(err).Str("provider", route.Provider).Msg("API key resolution failed")
		writeJSONError(w, http.StatusInternalServerError, "provider key not available")
		return
	}

	// Rewrite only the model field, leaving every other request field (system,
	// messages, tools, stream options, …) untouched.
	rewritten, err := rewriteModelField(body, route.Model)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "failed to rewrite request model")
		return
	}

	refReq, err := prov.BuildRequest(r.Context(), rewritten, messagesPath, apiKey)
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

	if g.ssrf != nil {
		if err := g.ssrf.Check(upstreamURL); err != nil {
			g.logger.Warn().Err(err).Str("trace_id", traceID).Msg("SSRF check blocked upstream URL")
			g.emitAuditEvent(traceID, claims, route.Provider, route.Model, http.StatusForbidden,
				time.Since(start).Milliseconds(), true, "ssrf_blocked")
			writeJSONError(w, http.StatusForbidden, "upstream not allowed")
			return
		}
	}

	r.Body = io.NopCloser(bytes.NewReader(rewritten))
	r.ContentLength = int64(len(rewritten))

	proxy := &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = upstreamURL.Scheme
			req.URL.Host = upstreamURL.Host
			req.URL.Path = messagesPath
			req.Host = upstreamURL.Host
			// Replace headers wholesale: drops the caller's JWT and sets the
			// provider credentials (x-api-key, anthropic-version, content-type).
			req.Header = upstreamHeaders.Clone()
		},
		ErrorHandler: func(rw http.ResponseWriter, req *http.Request, err error) {
			if req.Context().Err() != nil {
				return
			}
			g.logger.Error().Err(err).Msg("proxy upstream error")
			writeJSONError(rw, http.StatusBadGateway, "upstream request failed")
		},
	}

	rw := newBodyTee(w)
	proxy.ServeHTTP(rw, r)

	latencyMs := time.Since(start).Milliseconds()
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

// rewriteModelField replaces the top-level "model" value in a JSON body while
// preserving every other field (via RawMessage round-trip).
func rewriteModelField(body []byte, model string) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(model)
	if err != nil {
		return nil, err
	}
	fields["model"] = encoded
	return json.Marshal(fields)
}
