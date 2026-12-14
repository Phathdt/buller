package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// writeBody drives a bodyTee the way httputil.ReverseProxy would: set
// Content-Type, write the header, then stream the given chunks.
func writeBody(tee *bodyTee, contentType string, chunks ...string) {
	tee.Header().Set("Content-Type", contentType)
	tee.WriteHeader(http.StatusOK)
	for _, c := range chunks {
		_, _ = tee.Write([]byte(c))
	}
}

func TestBodyTee_NonStreaming_ExtractsTokens(t *testing.T) {
	w := httptest.NewRecorder()
	tee := newBodyTee(w)
	body := `{"id":"msg-1","type":"message","usage":{"input_tokens":42,"output_tokens":17,"cache_creation_input_tokens":5,"cache_read_input_tokens":3}}`
	writeBody(tee, "application/json", body)

	in, out, cw, cr := tee.Tokens()
	require.Equal(t, 42, in)
	require.Equal(t, 17, out)
	require.Equal(t, 5, cw)
	require.Equal(t, 3, cr)
}

func TestBodyTee_NonStreaming_BodyForwarded(t *testing.T) {
	w := httptest.NewRecorder()
	tee := newBodyTee(w)
	body := `{"id":"msg-1","type":"message","usage":{"input_tokens":1,"output_tokens":2}}`
	writeBody(tee, "application/json", body)

	require.Equal(t, body, w.Body.String())
}

func TestBodyTee_NonStreaming_OpenAIUsageShape(t *testing.T) {
	// OpenAI-compat responses report prompt_tokens/completion_tokens instead
	// of Anthropic input/output token keys; cache fields map to zero.
	w := httptest.NewRecorder()
	tee := newBodyTee(w)
	body := `{"id":"cmpl-1","usage":{"prompt_tokens":100,"completion_tokens":50}}`
	writeBody(tee, "application/json", body)

	in, out, cw, cr := tee.Tokens()
	require.Equal(t, 100, in)
	require.Equal(t, 50, out)
	require.Equal(t, 0, cw)
	require.Equal(t, 0, cr)
}

func TestBodyTee_NonStreaming_StatusCodeCaptured(t *testing.T) {
	w := httptest.NewRecorder()
	tee := newBodyTee(w)
	tee.Header().Set("Content-Type", "application/json")
	tee.WriteHeader(http.StatusBadRequest)

	require.Equal(t, http.StatusBadRequest, tee.StatusCode())
}

func TestBodyTee_Streaming_ExtractsFromMessageStart(t *testing.T) {
	w := httptest.NewRecorder()
	tee := newBodyTee(w)
	line := `data: {"type":"message_start","message":{"usage":{"input_tokens":100,"cache_creation_input_tokens":10,"cache_read_input_tokens":2}}}` + "\n"
	writeBody(tee, "text/event-stream", line)

	in, _, cw, cr := tee.Tokens()
	require.Equal(t, 100, in)
	require.Equal(t, 10, cw)
	require.Equal(t, 2, cr)
}

func TestBodyTee_Streaming_ExtractsFromMessageDelta(t *testing.T) {
	w := httptest.NewRecorder()
	tee := newBodyTee(w)
	lines := `data: {"type":"message_start","message":{"usage":{"input_tokens":10}}}` + "\n" +
		`data: {"type":"message_delta","usage":{"output_tokens":50}}` + "\n"
	writeBody(tee, "text/event-stream", lines)

	in, out, _, _ := tee.Tokens()
	require.Equal(t, 10, in)
	require.Equal(t, 50, out)
}

func TestBodyTee_Streaming_ChunkSplitAtLineEnd(t *testing.T) {
	// Two Write calls: the first ends mid-line so the SSE tail buffer must
	// carry the partial line into the second call.
	w := httptest.NewRecorder()
	tee := newBodyTee(w)
	full := `data: {"type":"message_start","message":{"usage":{"input_tokens":77,"cache_creation_input_tokens":3,"cache_read_input_tokens":1}}}` + "\n"

	tee.Header().Set("Content-Type", "text/event-stream")
	tee.WriteHeader(http.StatusOK)
	half := len(full) / 2
	_, err := tee.Write([]byte(full[:half]))
	require.NoError(t, err)
	_, err = tee.Write([]byte(full[half:]))
	require.NoError(t, err)

	in, _, cw, cr := tee.Tokens()
	require.Equal(t, 77, in)
	require.Equal(t, 3, cw)
	require.Equal(t, 1, cr)
}

func TestBodyTee_Streaming_BytesForwardedImmediately(t *testing.T) {
	// Bytes must be present in the underlying writer before Tokens() runs,
	// proving Write never holds data back for scanning.
	w := httptest.NewRecorder()
	tee := newBodyTee(w)
	chunk := `data: {"type":"message_start","message":{"usage":{"input_tokens":1}}}` + "\n"
	writeBody(tee, "text/event-stream", chunk)

	require.Equal(t, chunk, w.Body.String())
}

func TestBodyTee_NoUsageBlock_ZeroTokens(t *testing.T) {
	w := httptest.NewRecorder()
	tee := newBodyTee(w)
	writeBody(tee, "application/json", `{"id":"msg-1","type":"message"}`)

	in, out, cw, cr := tee.Tokens()
	require.Equal(t, 0, in)
	require.Equal(t, 0, out)
	require.Equal(t, 0, cw)
	require.Equal(t, 0, cr)
}

func TestBodyTee_Streaming_IgnoresNonDataAndDoneLines(t *testing.T) {
	w := httptest.NewRecorder()
	tee := newBodyTee(w)
	lines := "event: message_start\n" +
		`data: {"type":"message_start","message":{"usage":{"input_tokens":9}}}` + "\n" +
		"data: [DONE]\n" +
		"\n"
	writeBody(tee, "text/event-stream", lines)

	in, out, cw, cr := tee.Tokens()
	require.Equal(t, 9, in)
	require.Equal(t, 0, out)
	require.Equal(t, 0, cw)
	require.Equal(t, 0, cr)
}
