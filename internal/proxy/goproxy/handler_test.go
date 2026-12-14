package goproxy

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
)

// staticCred satisfies credential.Provider with a fixed token value.
type staticCred struct{ token string }

func (c *staticCred) Token(_ context.Context) (string, error) {
	if c.token == "" {
		return "", fmt.Errorf("no token")
	}
	return c.token, nil
}

// testApp wraps a Fiber app around the goproxy handler.
func testApp(h fiber.Handler) *fiber.App {
	app := fiber.New()
	app.Get("/goproxy/*", h)
	return app
}

func TestGoProxy_PublicList_ForwardsToUpstream(t *testing.T) {
	var gotPath, gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("v1.0.0\n"))
	}))
	t.Cleanup(upstream.Close)

	handler := NewHandler(Config{
		UpstreamProxy:   upstream.URL,
		PrivatePrefixes: nil, // no private prefixes → everything is public
	})
	app := testApp(handler)

	req, _ := http.NewRequest(http.MethodGet, "/goproxy/github.com/pkg/errors/@v/list", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	require.Contains(t, string(body), "v1.0.0")

	require.Equal(t, "/github.com/pkg/errors/@v/list", gotPath)
	require.Empty(t, gotAuth, "public path must not receive Authorization header")
}

func TestGoProxy_PublicZip_PassesThroughBody(t *testing.T) {
	payload := []byte("fake-zip-bytes")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	t.Cleanup(upstream.Close)

	handler := NewHandler(Config{
		UpstreamProxy:   upstream.URL,
		PrivatePrefixes: nil,
	})
	app := testApp(handler)

	req, _ := http.NewRequest(http.MethodGet, "/goproxy/github.com/pkg/errors/@v/v0.9.1.zip", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	got, _ := io.ReadAll(resp.Body)
	require.Equal(t, payload, got)
}

// --- Private-path tests ---

// buildPrivateHandlerWithStubs wires a handler whose GitHub API and raw
// content calls go to the supplied stub servers.
func buildPrivateHandlerWithStubs(t *testing.T, ghAPI, ghRaw *httptest.Server) fiber.Handler {
	t.Helper()
	if ghAPI != nil {
		apiBaseOverride = ghAPI.URL
	}
	if ghRaw != nil {
		rawBaseOverride = ghRaw.URL
	}
	t.Cleanup(func() {
		apiBaseOverride = ""
		rawBaseOverride = ""
	})
	return NewHandler(Config{
		UpstreamProxy:   "http://unused-upstream:9999",
		PrivatePrefixes: []string{"github.com/your-org"},
		GitHubCred:      &staticCred{token: "ghp_test"},
	})
}

func TestGoProxy_PrivateInfo_ReturnsVersionJSON(t *testing.T) {
	handler := buildPrivateHandlerWithStubs(t, nil, nil)
	app := testApp(handler)

	req, _ := http.NewRequest(http.MethodGet, "/goproxy/github.com/your-org/repo/@v/v1.2.3.info", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	var info struct {
		Version string `json:"Version"`
	}
	require.NoError(t, json.Unmarshal(body, &info))
	require.Equal(t, "v1.2.3", info.Version)
}

func TestGoProxy_PrivateMod_FetchesGoMod(t *testing.T) {
	var gotPath, gotAuth string
	rawStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("module github.com/your-org/repo\n\ngo 1.21\n"))
	}))
	t.Cleanup(rawStub.Close)

	handler := buildPrivateHandlerWithStubs(t, nil, rawStub)
	app := testApp(handler)

	req, _ := http.NewRequest(http.MethodGet, "/goproxy/github.com/your-org/repo/@v/v1.2.3.mod", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	require.Contains(t, string(body), "module github.com/your-org/repo")

	// Raw path: /<owner>/<repo>/<tag>/go.mod
	require.Equal(t, "/your-org/repo/v1.2.3/go.mod", gotPath)
	require.Equal(t, "Bearer ghp_test", gotAuth)
}

func TestGoProxy_PrivateList_FromTags(t *testing.T) {
	apiStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tags := []map[string]string{
			{"name": "v1.0.0"},
			{"name": "v1.1.0"},
			{"name": "not-semver"},
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(tags)
	}))
	t.Cleanup(apiStub.Close)

	handler := buildPrivateHandlerWithStubs(t, apiStub, nil)
	app := testApp(handler)

	req, _ := http.NewRequest(http.MethodGet, "/goproxy/github.com/your-org/repo/@v/list", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	require.Contains(t, string(body), "v1.0.0\n")
	require.Contains(t, string(body), "v1.1.0\n")
	require.NotContains(t, string(body), "not-semver")
}

func TestGoProxy_PrivateZip_RewrittenLayout(t *testing.T) {
	// Build a minimal zipball in GitHub style: root dir "repo-abc123/".
	sourceBall := buildGitHubZipball(t, "repo-abc123", map[string]string{
		"go.mod":          "module github.com/your-org/repo\ngo 1.21\n",
		"main.go":         "package main\n",
		"pkg/util/util.go": "package util\n",
	})

	apiStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(sourceBall)
	}))
	t.Cleanup(apiStub.Close)

	handler := buildPrivateHandlerWithStubs(t, apiStub, nil)
	app := testApp(handler)

	req, _ := http.NewRequest(http.MethodGet, "/goproxy/github.com/your-org/repo/@v/v1.0.0.zip", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	respBytes, _ := io.ReadAll(resp.Body)

	// Parse the rewritten zip and verify entry layout.
	zr, err := zip.NewReader(bytes.NewReader(respBytes), int64(len(respBytes)))
	require.NoError(t, err)

	entryNames := make(map[string]bool)
	for _, f := range zr.File {
		entryNames[f.Name] = true
	}

	wantPrefix := "github.com/your-org/repo@v1.0.0/"
	require.True(t, entryNames[wantPrefix+"go.mod"],
		"expected %s in zip entries %v", wantPrefix+"go.mod", entryNames)
	require.True(t, entryNames[wantPrefix+"main.go"],
		"expected %s in zip entries %v", wantPrefix+"main.go", entryNames)
	require.True(t, entryNames[wantPrefix+"pkg/util/util.go"],
		"expected %s in zip entries %v", wantPrefix+"pkg/util/util.go", entryNames)
}

func TestGoProxy_NoAtVMarker_404(t *testing.T) {
	handler := NewHandler(Config{
		UpstreamProxy:   "http://unused:9999",
		PrivatePrefixes: nil,
	})
	app := testApp(handler)

	req, _ := http.NewRequest(http.MethodGet, "/goproxy/github.com/foo", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestGoProxy_NilGitHubCred_PrivatePath_502(t *testing.T) {
	handler := NewHandler(Config{
		UpstreamProxy:   "http://unused:9999",
		PrivatePrefixes: []string{"github.com/your-org"},
		GitHubCred:      nil,
	})
	app := testApp(handler)

	req, _ := http.NewRequest(http.MethodGet, "/goproxy/github.com/your-org/repo/@v/list", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusBadGateway, resp.StatusCode)
}

// TestGoProxy_EscapedModulePath verifies that the !-encoded uppercase paths
// (e.g. github.com/!azure/sdk) are correctly unescaped before routing.
func TestGoProxy_EscapedModulePath(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("v0.1.0\n"))
	}))
	t.Cleanup(upstream.Close)

	handler := NewHandler(Config{
		UpstreamProxy:   upstream.URL,
		PrivatePrefixes: nil,
	})
	app := testApp(handler)

	// !azure decodes to Azure; path is forwarded verbatim (with escaping) to upstream.
	req, _ := http.NewRequest(http.MethodGet, "/goproxy/github.com/!azure/sdk/@v/list", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	// Upstream received the original encoded path.
	require.Contains(t, gotPath, "!azure")
}

// --- helpers ---

// buildGitHubZipball creates a zip archive in GitHub zipball style where all
// entries sit under a single root directory named rootDir.
func buildGitHubZipball(t *testing.T, rootDir string, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	// Directory entry
	_, err := w.Create(rootDir + "/")
	require.NoError(t, err)
	for name, content := range files {
		f, err := w.Create(rootDir + "/" + name)
		require.NoError(t, err)
		_, err = f.Write([]byte(content))
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	return buf.Bytes()
}

// --- Unit tests for helpers ---

func TestUnescapePath_RoundTrip(t *testing.T) {
	cases := []struct {
		escaped   string
		unescaped string
	}{
		{"github.com/pkg/errors", "github.com/pkg/errors"},
		{"github.com/!azure/azure-sdk-for-go", "github.com/Azure/azure-sdk-for-go"},
		{"github.com/!my!org/pkg", "github.com/MyOrg/pkg"},
	}
	for _, tc := range cases {
		got, err := unescapePath(tc.escaped)
		require.NoError(t, err, "input: %q", tc.escaped)
		require.Equal(t, tc.unescaped, got)
		// Verify round-trip: escape the unescaped form and compare.
		require.Equal(t, tc.escaped, escapePath(tc.unescaped))
	}
}

func TestRewriteZipToProxyLayout_SizeCapEnforced(t *testing.T) {
	ball := buildGitHubZipball(t, "root", map[string]string{"go.mod": "module x"})
	_, err := rewriteZipToProxyLayout(ball, "example.com/m", "v1.0.0", 1)
	require.Error(t, err, "should error when size cap is exceeded")
}
