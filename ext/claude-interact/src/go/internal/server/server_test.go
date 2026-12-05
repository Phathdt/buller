package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/gofiber/fiber/v3"
)

type fakeRunner struct {
	calls      [][]anthropic.BetaMessageParam
	replies    []string
	replyIndex int
	err        error
}

func (f *fakeRunner) Run(_ context.Context, conversation []anthropic.BetaMessageParam) (*anthropic.BetaMessage, error) {
	f.calls = append(f.calls, append([]anthropic.BetaMessageParam(nil), conversation...))
	if f.err != nil {
		return nil, f.err
	}

	if f.replyIndex >= len(f.replies) {
		return nil, fmt.Errorf("fakeRunner: no reply for call %d", f.replyIndex)
	}
	text := f.replies[f.replyIndex]
	callIndex := f.replyIndex
	f.replyIndex++

	raw := fmt.Sprintf(`{
		"id": "msg_%d",
		"type": "message",
		"role": "assistant",
		"model": "claude-test",
		"content": [{"type": "text", "text": %q}],
		"stop_reason": "end_turn",
		"usage": {"input_tokens": 1, "output_tokens": 1}
	}`, callIndex, text)

	var message anthropic.BetaMessage
	if err := json.Unmarshal([]byte(raw), &message); err != nil {
		return nil, err
	}
	return &message, nil
}

func doRequest(t *testing.T, app *fiber.App, method, path, body string) (int, map[string]string) {
	t.Helper()

	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	var payload map[string]string
	if len(data) > 0 {
		if err := json.Unmarshal(data, &payload); err != nil {
			t.Fatalf("decode response %q: %v", data, err)
		}
	}

	return resp.StatusCode, payload
}

func TestHealth(t *testing.T) {
	app := NewAgent(&fakeRunner{}).App()

	status, payload := doRequest(t, app, http.MethodGet, "/health", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	if payload["status"] != "ok" {
		t.Errorf("status payload = %q, want ok", payload["status"])
	}
}

func TestMessagePersistsConversation(t *testing.T) {
	runner := &fakeRunner{replies: []string{"first reply", "second reply"}}
	app := NewAgent(runner).App()

	status, payload := doRequest(t, app, http.MethodPost, "/message", `{"message":"hello"}`)
	if status != http.StatusOK {
		t.Fatalf("first status = %d, want 200", status)
	}
	if payload["response"] != "first reply" {
		t.Errorf("first response = %q", payload["response"])
	}

	status, payload = doRequest(t, app, http.MethodPost, "/message", `{"message":"again"}`)
	if status != http.StatusOK {
		t.Fatalf("second status = %d, want 200", status)
	}
	if payload["response"] != "second reply" {
		t.Errorf("second response = %q", payload["response"])
	}

	if len(runner.calls) != 2 {
		t.Fatalf("runner calls = %d, want 2", len(runner.calls))
	}

	second := runner.calls[1]
	if len(second) != 3 {
		t.Fatalf("second call conversation length = %d, want 3", len(second))
	}
	if second[0].OfUser == nil || second[1].OfAssistant == nil || second[2].OfUser == nil {
		t.Fatalf("conversation roles not user/assistant/user: %+v", second)
	}
	if got := second[0].OfUser.Content[0].OfText.Text; got != "hello" {
		t.Errorf("first user message = %q", got)
	}
	if got := second[2].OfUser.Content[0].OfText.Text; got != "again" {
		t.Errorf("second user message = %q", got)
	}
}

func TestMessageRejectsEmptyInput(t *testing.T) {
	app := NewAgent(&fakeRunner{}).App()

	for _, body := range []string{`{}`, `{"message":""}`, `{"message":"   "}`, `not-json`} {
		status, _ := doRequest(t, app, http.MethodPost, "/message", body)
		if status != http.StatusBadRequest {
			t.Errorf("body %q: status = %d, want 400", body, status)
		}
	}
}

func TestRunnerErrorDoesNotCommitConversation(t *testing.T) {
	runner := &fakeRunner{err: errors.New("api unavailable")}
	app := NewAgent(runner).App()

	status, payload := doRequest(t, app, http.MethodPost, "/message", `{"message":"hello"}`)
	if status != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", status)
	}
	if payload["error"] == "" {
		t.Error("expected error message in response")
	}

	runner.err = nil
	runner.replies = []string{"recovered"}

	status, _ = doRequest(t, app, http.MethodPost, "/message", `{"message":"retry"}`)
	if status != http.StatusOK {
		t.Fatalf("retry status = %d, want 200", status)
	}

	last := runner.calls[len(runner.calls)-1]
	if len(last) != 1 {
		t.Fatalf("conversation after failure length = %d, want 1", len(last))
	}
	if got := last[0].OfUser.Content[0].OfText.Text; got != "retry" {
		t.Errorf("conversation contains %q, want only retry", got)
	}
}
