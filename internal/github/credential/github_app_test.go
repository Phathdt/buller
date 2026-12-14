package credential

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// generateTestKey creates a 1024-bit RSA key for use in tests only.
// 1024-bit keys are intentionally small for test speed — never use in production.
func generateTestKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	require.NoError(t, err)
	return key
}

// pemEncodeKey encodes an RSA private key as a PKCS#1 PEM block.
func pemEncodeKey(t *testing.T, key *rsa.PrivateKey) string {
	t.Helper()
	block := &pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	}
	return string(pem.EncodeToMemory(block))
}

// newTestProvider builds a GitHubAppProvider pointing at the given test server base URL.
func newTestProvider(t *testing.T, serverURL string) *GitHubAppProvider {
	t.Helper()
	key := generateTestKey(t)
	pemStr := pemEncodeKey(t, key)
	p, err := NewGitHubAppProvider("123456", "789", pemStr)
	require.NoError(t, err)
	p.apiBase = serverURL
	return p
}

// installationTokenResponse serialises a fake GitHub access_tokens response.
func installationTokenResponse(token string, expiresAt time.Time) []byte {
	b, _ := json.Marshal(map[string]string{
		"token":      token,
		"expires_at": expiresAt.UTC().Format(time.RFC3339),
	})
	return b
}

// TestGitHubAppProvider_TokenFromCache verifies that a second Token() call does
// not hit the upstream API when the cached token is still fresh.
func TestGitHubAppProvider_TokenFromCache(t *testing.T) {
	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		w.Write(installationTokenResponse("tok-cached", time.Now().Add(1*time.Hour)))
	}))
	defer srv.Close()

	p := newTestProvider(t, srv.URL)
	ctx := context.Background()

	tok1, err := p.Token(ctx)
	require.NoError(t, err)
	require.Equal(t, "tok-cached", tok1)
	require.Equal(t, 1, callCount)

	tok2, err := p.Token(ctx)
	require.NoError(t, err)
	require.Equal(t, "tok-cached", tok2)
	// Second call must reuse the cache — no additional API request.
	require.Equal(t, 1, callCount, "expected cache hit on second call, but API was called again")
}

// TestGitHubAppProvider_RefreshesNearExpiry verifies that Token() fetches a new
// token when the cached one expires within 5 minutes.
func TestGitHubAppProvider_RefreshesNearExpiry(t *testing.T) {
	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		token := fmt.Sprintf("tok-%d", callCount)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		w.Write(installationTokenResponse(token, time.Now().Add(1*time.Hour)))
	}))
	defer srv.Close()

	p := newTestProvider(t, srv.URL)

	// Inject a cached token that expires in 3 minutes (within the 5-min refresh window).
	p.cached = "tok-stale"
	p.expiresAt = time.Now().Add(3 * time.Minute)

	tok, err := p.Token(context.Background())
	require.NoError(t, err)
	require.Equal(t, "tok-1", tok, "expected a fresh token because cached one is near expiry")
	require.Equal(t, 1, callCount)
}

// TestGitHubAppProvider_APIError verifies that a non-2xx GitHub response
// propagates as an error from Token().
func TestGitHubAppProvider_APIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"message":"Bad credentials"}`))
	}))
	defer srv.Close()

	p := newTestProvider(t, srv.URL)
	_, err := p.Token(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "401")
}

// TestGitHubAppProvider_Base64Key verifies that NewGitHubAppProvider correctly
// loads a private key supplied as a base64-encoded PEM string.
func TestGitHubAppProvider_Base64Key(t *testing.T) {
	key := generateTestKey(t)
	pemStr := pemEncodeKey(t, key)
	b64Key := base64.StdEncoding.EncodeToString([]byte(pemStr))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		w.Write(installationTokenResponse("tok-b64", time.Now().Add(1*time.Hour)))
	}))
	defer srv.Close()

	p, err := NewGitHubAppProvider("111", "222", b64Key)
	require.NoError(t, err, "base64-encoded PEM key should load without error")
	p.apiBase = srv.URL

	tok, err := p.Token(context.Background())
	require.NoError(t, err)
	require.Equal(t, "tok-b64", tok)
}
