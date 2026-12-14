package gitproxy

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/rs/zerolog"
)

// stubProvider is a credential.Provider that returns a fixed token or error.
type stubProvider struct {
	token string
	err   error
}

func (s *stubProvider) Token(_ context.Context) (string, error) {
	return s.token, s.err
}

// newTestApp wraps NewHandler in a Fiber app suitable for testing.
func newTestApp(cfg Config) *fiber.App {
	app := fiber.New()
	app.All("/git/*", NewHandler(cfg))
	return app
}

// rewriteTransport rewrites outbound https:// requests to the given
// upstream http:// server, allowing httptest servers to stand in for
// real HTTPS hosts in unit tests.
type rewriteTransport struct {
	hostPort string // e.g. "127.0.0.1:PORT"
}

func (t *rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = "http"
	clone.URL.Host = t.hostPort
	return http.DefaultTransport.RoundTrip(clone)
}

// newRewriteClient returns an *http.Client whose transport rewrites
// https://ANY-HOST/... to http://hostPort/... for a local httptest server.
func newRewriteClient(srvURL string) *http.Client {
	hostPort := strings.TrimPrefix(srvURL, "http://")
	return &http.Client{Transport: &rewriteTransport{hostPort: hostPort}}
}

// TestGitProxy_InfoRefs_InjectsAuth verifies that a GET to the info/refs
// discovery endpoint forwards an Authorization: Basic header whose decoded
// credentials use the GitHub PAT basic-auth format expected by git.
func TestGitProxy_InfoRefs_InjectsAuth(t *testing.T) {
	const fakeToken = "ghp_testtoken123"

	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("001e# service=git-upload-pack\n0000"))
	}))
	defer upstream.Close()

	hostOverride := strings.TrimPrefix(upstream.URL, "http://")

	cfg := Config{
		GitHubCred:   &stubProvider{token: fakeToken},
		AllowedHosts: []string{hostOverride},
		HTTPClient:   newRewriteClient(upstream.URL),
		Logger:       zerolog.Nop(),
	}

	app := newTestApp(cfg)

	req := httptest.NewRequest(
		http.MethodGet,
		fmt.Sprintf("/git/%s/org/repo.git/info/refs?service=git-upload-pack", hostOverride),
		nil,
	)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if !strings.HasPrefix(gotAuth, "Basic ") {
		t.Fatalf("Authorization header = %q, want Basic ...", gotAuth)
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(gotAuth, "Basic "))
	if err != nil {
		t.Fatalf("base64 decode Authorization: %v", err)
	}
	want := "x-oauth-basic:" + fakeToken
	if string(decoded) != want {
		t.Fatalf("decoded creds = %q, want %q", string(decoded), want)
	}
}

// TestGitProxy_UploadPack_Streams verifies that a POST to git-upload-pack
// is forwarded upstream and the response body is streamed back with the
// correct Content-Type.
func TestGitProxy_UploadPack_Streams(t *testing.T) {
	const responseBody = "pack-data-payload"

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(responseBody))
	}))
	defer upstream.Close()

	hostOverride := strings.TrimPrefix(upstream.URL, "http://")

	cfg := Config{
		GitHubCred:   &stubProvider{token: "tok"},
		AllowedHosts: []string{hostOverride},
		HTTPClient:   newRewriteClient(upstream.URL),
		Logger:       zerolog.Nop(),
	}

	app := newTestApp(cfg)

	req := httptest.NewRequest(
		http.MethodPost,
		fmt.Sprintf("/git/%s/org/repo.git/git-upload-pack", hostOverride),
		strings.NewReader("0032want abc123\n0000"),
	)
	req.Header.Set("Content-Type", "application/x-git-upload-pack-request")

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != responseBody {
		t.Fatalf("body = %q, want %q", body, responseBody)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/x-git-upload-pack-result" {
		t.Fatalf("Content-Type = %q, want application/x-git-upload-pack-result", ct)
	}
}

// TestGitProxy_ReceivePack_Forbidden verifies that git-receive-pack (push)
// is always rejected with 403, regardless of credentials.
func TestGitProxy_ReceivePack_Forbidden(t *testing.T) {
	cfg := Config{
		GitHubCred:   &stubProvider{token: "tok"},
		AllowedHosts: []string{"github.com"},
		Logger:       zerolog.Nop(),
	}

	app := newTestApp(cfg)

	req := httptest.NewRequest(
		http.MethodPost,
		"/git/github.com/org/repo.git/git-receive-pack",
		strings.NewReader(""),
	)

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "git push not allowed") {
		t.Fatalf("body = %q, want message containing 'git push not allowed'", body)
	}
}

// TestGitProxy_SSRFBlocked verifies that requests targeting a host not in
// the allow list are rejected with 403 to prevent SSRF.
func TestGitProxy_SSRFBlocked(t *testing.T) {
	cfg := Config{
		GitHubCred:   &stubProvider{token: "tok"},
		AllowedHosts: []string{"github.com"},
		Logger:       zerolog.Nop(),
	}

	app := newTestApp(cfg)

	req := httptest.NewRequest(
		http.MethodGet,
		"/git/evil.internal/repo.git/info/refs?service=git-upload-pack",
		nil,
	)

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
}

// TestGitProxy_CredentialError verifies that a credential provider error
// results in a 502 Bad Gateway response.
func TestGitProxy_CredentialError(t *testing.T) {
	cfg := Config{
		GitHubCred:   &stubProvider{err: fmt.Errorf("token store unavailable")},
		AllowedHosts: []string{"github.com"},
		Logger:       zerolog.Nop(),
	}

	app := newTestApp(cfg)

	req := httptest.NewRequest(
		http.MethodGet,
		"/git/github.com/org/repo.git/info/refs?service=git-upload-pack",
		nil,
	)

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", resp.StatusCode)
	}
}
