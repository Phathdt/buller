package anthropic_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/phathdt/buller/internal/llm/providers/anthropic"
	"github.com/stretchr/testify/require"
)

func TestAdapter_Name(t *testing.T) {
	a := anthropic.New()
	require.Equal(t, "anthropic", a.Name())
}

func TestAdapter_TranslateRequest_Basic(t *testing.T) {
	a := anthropic.New()
	body := []byte(`{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hello"}],"stream":false}`)

	translated, path, err := a.TranslateRequest(body, "claude-sonnet-5-5")
	require.NoError(t, err)
	require.Equal(t, "/v1/messages", path)

	var out map[string]any
	require.NoError(t, json.Unmarshal(translated, &out))
	require.Equal(t, "claude-sonnet-5-5", out["model"])
	require.EqualValues(t, 4096, out["max_tokens"])
	require.False(t, out["stream"].(bool))

	msgs := out["messages"].([]any)
	require.Len(t, msgs, 1)
	require.Equal(t, "user", msgs[0].(map[string]any)["role"])
}

func TestAdapter_TranslateRequest_SystemMessage(t *testing.T) {
	a := anthropic.New()
	body := []byte(`{
		"model": "claude-haiku-5-5",
		"messages": [
			{"role": "system", "content": "You are helpful."},
			{"role": "user",   "content": "ping"}
		],
		"stream": true
	}`)

	translated, _, err := a.TranslateRequest(body, "claude-haiku-5-5")
	require.NoError(t, err)

	var out map[string]any
	require.NoError(t, json.Unmarshal(translated, &out))

	// system message extracted to top-level field
	require.Equal(t, "You are helpful.", out["system"])

	// only the user message remains in messages
	msgs := out["messages"].([]any)
	require.Len(t, msgs, 1)
	require.Equal(t, "user", msgs[0].(map[string]any)["role"])
}

func TestAdapter_TranslateRequest_ExplicitMaxTokens(t *testing.T) {
	a := anthropic.New()
	maxTok := 1024
	body, _ := json.Marshal(map[string]any{
		"model":      "claude-opus-5-5",
		"messages":   []map[string]string{{"role": "user", "content": "hi"}},
		"max_tokens": maxTok,
	})

	translated, _, err := a.TranslateRequest(body, "claude-opus-5-5")
	require.NoError(t, err)

	var out map[string]any
	require.NoError(t, json.Unmarshal(translated, &out))
	require.EqualValues(t, 1024, out["max_tokens"])
}

func TestAdapter_TranslateRequest_UnsupportedModel(t *testing.T) {
	a := anthropic.New()
	body := []byte(`{"model":"gpt-4","messages":[]}`)
	_, _, err := a.TranslateRequest(body, "gpt-4")
	require.Error(t, err)
	require.Contains(t, err.Error(), "unsupported model")
}

func TestAdapter_BuildRequest_Headers(t *testing.T) {
	a := anthropic.NewWithBaseURL("https://api.example.com")
	body := []byte(`{"model":"claude-sonnet-5-5","messages":[],"max_tokens":100}`)

	req, err := a.BuildRequest(context.Background(), body, "/v1/messages", "sk-test-key")
	require.NoError(t, err)

	require.Equal(t, http.MethodPost, req.Method)
	require.Equal(t, "https://api.example.com/v1/messages", req.URL.String())
	require.Equal(t, "sk-test-key", req.Header.Get("x-api-key"))
	require.Equal(t, "2023-06-01", req.Header.Get("anthropic-version"))
	require.Equal(t, "application/json", req.Header.Get("content-type"))

	// body is readable and matches input
	got, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	require.Equal(t, body, got)
}
