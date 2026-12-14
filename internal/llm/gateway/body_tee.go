package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
)

// bodyTee wraps an http.ResponseWriter used by httputil.ReverseProxy. It
// captures the response status code, forwards every byte to the client
// immediately (required for SSE latency), and extracts Anthropic token usage
// counts from the proxied body on the side.
type bodyTee struct {
	http.ResponseWriter
	mu   sync.Mutex
	code int

	streaming      bool
	streamingSet   bool
	buf            bytes.Buffer // non-streaming body accumulator
	parsed         bool         // guards parseBodyUsage from running twice
	tail           []byte       // incomplete SSE line carried across Write calls
	in, out        int
	cacheW, cacheR int
}

// newBodyTee wraps w for status capture and token extraction.
func newBodyTee(w http.ResponseWriter) *bodyTee {
	return &bodyTee{ResponseWriter: w, code: http.StatusOK}
}

// WriteHeader records the status code and classifies the response as streaming
// based on the Content-Type header set so far.
func (b *bodyTee) WriteHeader(code int) {
	b.mu.Lock()
	b.code = code
	if !b.streamingSet {
		b.streaming = isSSEContentType(b.Header().Get("Content-Type"))
		b.streamingSet = true
	}
	b.mu.Unlock()
	b.ResponseWriter.WriteHeader(code)
}

// Write tees p to the underlying writer first, then feeds p to the extractor.
// The client never waits for token scanning.
func (b *bodyTee) Write(p []byte) (int, error) {
	n, err := b.ResponseWriter.Write(p)
	b.mu.Lock()
	b.extract(p)
	b.mu.Unlock()
	return n, err
}

// Flush forwards to the underlying http.Flusher so SSE chunks reach the
// client without buffering.
func (b *bodyTee) Flush() {
	if f, ok := b.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// StatusCode returns the status code set by the proxied response.
func (b *bodyTee) StatusCode() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.code
}

// Tokens returns the extracted usage counts after the proxy call completes.
func (b *bodyTee) Tokens() (input, output, cacheWrite, cacheRead int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.streaming {
		b.parseBodyUsage()
	}
	return b.in, b.out, b.cacheW, b.cacheR
}

// extract ingests one Write payload. Callers must hold b.mu.
func (b *bodyTee) extract(p []byte) {
	if !b.streamingSet {
		b.streaming = isSSEContentType(b.Header().Get("Content-Type"))
		b.streamingSet = true
	}
	if !b.streaming {
		// Status code only matters for classification; body parsing is deferred
		// to Tokens() to keep the response path minimal.
		b.buf.Write(p)
		return
	}
	b.scanSSE(p)
}

// parseBodyUsage parses the accumulated non-streaming body once. Callers must
// hold b.mu. It covers both Anthropic native usage keys and OpenAI-compat
// prompt/completion token names, since ServeHTTP proxies translated requests
// whose upstream still replies in Anthropic format, and future OpenAI-shaped
// upstreams reply with prompt_tokens/completion_tokens.
func (b *bodyTee) parseBodyUsage() {
	if b.buf.Len() == 0 || b.parsed {
		return
	}
	b.parsed = true
	var body struct {
		Usage *struct {
			InputTokens              *int `json:"input_tokens"`
			OutputTokens             *int `json:"output_tokens"`
			PromptTokens             *int `json:"prompt_tokens"`
			CompletionTokens         *int `json:"completion_tokens"`
			CacheCreationInputTokens *int `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     *int `json:"cache_read_input_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(b.buf.Bytes(), &body); err != nil || body.Usage == nil {
		return
	}
	u := body.Usage
	if u.InputTokens != nil {
		b.in = *u.InputTokens
	} else if u.PromptTokens != nil {
		b.in = *u.PromptTokens
	}
	if u.OutputTokens != nil {
		b.out = *u.OutputTokens
	} else if u.CompletionTokens != nil {
		b.out = *u.CompletionTokens
	}
	if u.CacheCreationInputTokens != nil {
		b.cacheW = *u.CacheCreationInputTokens
	}
	if u.CacheReadInputTokens != nil {
		b.cacheR = *u.CacheReadInputTokens
	}
}

// messageStartUsage covers the SSE message_start event usage block.
type messageStartUsage struct {
	InputTokens              int `json:"input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

// messageDeltaUsage covers the SSE message_delta event usage block.
type messageDeltaUsage struct {
	OutputTokens int `json:"output_tokens"`
}

// scanSSE processes one streaming Write payload, carrying any trailing
// partial line into the next call. Callers must hold b.mu.
func (b *bodyTee) scanSSE(p []byte) {
	buf := append(b.tail, p...)
	b.tail = nil

	for len(buf) > 0 {
		idx := bytes.IndexByte(buf, '\n')
		if idx < 0 {
			b.tail = buf
			return
		}
		line := buf[:idx]
		buf = buf[idx+1:]
		b.consumeSSELine(line)
	}
}

// consumeSSELine parses one complete SSE line and records usage fields.
// Callers must hold b.mu.
func (b *bodyTee) consumeSSELine(line []byte) {
	trimmed := strings.TrimSpace(string(line))
	payload, ok := strings.CutPrefix(trimmed, "data:")
	if !ok {
		return
	}
	payload = strings.TrimSpace(payload)
	if payload == "" || payload == "[DONE]" {
		return
	}

	var event struct {
		Type    string          `json:"type"`
		Message json.RawMessage `json:"message"`
		Usage   json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal([]byte(payload), &event); err != nil {
		return
	}
	switch event.Type {
	case "message_start":
		var start struct {
			Usage messageStartUsage `json:"usage"`
		}
		if err := json.Unmarshal(event.Message, &start); err == nil {
			b.in = start.Usage.InputTokens
			b.cacheW = start.Usage.CacheCreationInputTokens
			b.cacheR = start.Usage.CacheReadInputTokens
		}
	case "message_delta":
		var u messageDeltaUsage
		if err := json.Unmarshal(event.Usage, &u); err == nil {
			b.out = u.OutputTokens
		}
	}
}

// isSSEContentType reports whether a Content-Type header marks an SSE stream.
func isSSEContentType(ct string) bool {
	if ct == "" {
		return false
	}
	mediaType := ct
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		mediaType = ct[:i]
	}
	return strings.TrimSpace(strings.ToLower(mediaType)) == "text/event-stream"
}
