package npmproxy

import (
	"archive/zip"
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
)

// startUpstream starts an httptest.Server and returns it.  The caller is
// responsible for calling Close on it.
func startUpstream(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// testApp wraps a fiber app around the given handler for testing.
func testApp(h fiber.Handler) *fiber.App {
	app := fiber.New()
	app.All("/npm/*", h)
	return app
}

func TestNpmProxy_PublicScope_NoAuth(t *testing.T) {
	var gotAuth string
	upstream := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"name":"lodash"}`))
	})

	handler := NewHandler(Config{
		UpstreamRegistry: upstream.URL,
		Token:            "tok",
		PrivateScopes:    []string{"@private-org"},
	})
	app := testApp(handler)

	req, _ := http.NewRequest(http.MethodGet, "/npm/@public-org/pkg", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Empty(t, gotAuth, "Authorization header must not be set for non-private scope")
}

func TestNpmProxy_PrivateScope_InjectsBearerToken(t *testing.T) {
	var gotAuth string
	upstream := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"name":"@myorg/pkg"}`))
	})

	handler := NewHandler(Config{
		UpstreamRegistry: upstream.URL,
		Token:            "tok",
		PrivateScopes:    []string{"@myorg"},
	})
	app := testApp(handler)

	req, _ := http.NewRequest(http.MethodGet, "/npm/@myorg/pkg", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "Bearer tok", gotAuth)
}

func TestNpmProxy_EmptyPrivateScopes_AllPrivate(t *testing.T) {
	var gotAuth string
	upstream := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	})

	handler := NewHandler(Config{
		UpstreamRegistry: upstream.URL,
		Token:            "secret",
		PrivateScopes:    nil, // empty → all private
	})
	app := testApp(handler)

	req, _ := http.NewRequest(http.MethodGet, "/npm/@any-scope/pkg", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, "Bearer secret", gotAuth)
}

func TestNpmProxy_UpstreamError_PassThrough(t *testing.T) {
	upstream := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"Not found"}`))
	})

	handler := NewHandler(Config{
		UpstreamRegistry: upstream.URL,
		Token:            "tok",
	})
	app := testApp(handler)

	req, _ := http.NewRequest(http.MethodGet, "/npm/@scope/missing", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusNotFound, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	require.Contains(t, string(body), "Not found")
}

func TestNpmProxy_UpstreamUnavailable_Returns502(t *testing.T) {
	// Use a port that is not listening.
	handler := NewHandler(Config{
		UpstreamRegistry: "http://127.0.0.1:1",
		Token:            "tok",
	})
	app := testApp(handler)

	req, _ := http.NewRequest(http.MethodGet, "/npm/@scope/pkg", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusBadGateway, resp.StatusCode)
}

func TestNpmProxy_GET_Unscoped_Package(t *testing.T) {
	var gotAuth string
	upstream := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"name":"lodash"}`))
	})

	handler := NewHandler(Config{
		UpstreamRegistry: upstream.URL,
		Token:            "tok",
		PrivateScopes:    []string{"@myorg"},
	})
	app := testApp(handler)

	req, _ := http.NewRequest(http.MethodGet, "/npm/lodash", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	// Unscoped packages never get credentials regardless of private scopes.
	require.Empty(t, gotAuth)
}

// TestNpmProxy_TarballDownload verifies that binary bodies (tarballs) are
// forwarded intact.  Uses a minimal valid zip body as a stand-in.
func TestNpmProxy_TarballDownload(t *testing.T) {
	tarball := buildMinimalZip(t)

	upstream := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(tarball)
	})

	handler := NewHandler(Config{
		UpstreamRegistry: upstream.URL,
	})
	app := testApp(handler)

	req, _ := http.NewRequest(http.MethodGet, "/npm/@scope/pkg/-/pkg-1.0.0.tgz", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	require.Equal(t, tarball, body)
}

// buildMinimalZip creates a tiny but valid zip archive in memory.
func buildMinimalZip(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.Create("package/package.json")
	require.NoError(t, err)
	_, _ = f.Write([]byte(`{"name":"pkg"}`))
	require.NoError(t, w.Close())
	return buf.Bytes()
}

// TestNpmProxy_UpstreamUnavailable_ConnectionRefused exercises the 502 path
// using a listener that immediately closes connections.
func TestNpmProxy_UpstreamUnavailable_ConnectionRefused(t *testing.T) {
	// Bind a port then close the listener so connections are refused.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	ln.Close()

	handler := NewHandler(Config{
		UpstreamRegistry: "http://" + addr,
		Token:            "tok",
		PrivateScopes:    []string{"@scope"},
	})
	app := testApp(handler)

	req, _ := http.NewRequest(http.MethodGet, "/npm/@scope/pkg", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusBadGateway, resp.StatusCode)
}
