package credential

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

// GitHubAppProvider mints GitHub installation access tokens using a GitHub App's
// private key. Tokens are cached and refreshed 5 minutes before expiry so
// callers never observe a stale credential.
type GitHubAppProvider struct {
	appID          string
	installationID string
	privateKey     *rsa.PrivateKey
	apiBase        string // default "https://api.github.com"; overridable in tests
	httpClient     *http.Client

	mu        sync.Mutex
	cached    string
	expiresAt time.Time
}

// NewGitHubAppProvider constructs a GitHubAppProvider. privateKeyPEM may be a
// raw PEM block (starting with "-----") or a base64-encoded PEM block (useful
// when embedding a multiline key in a single env-var value).
func NewGitHubAppProvider(appID, installationID, privateKeyPEM string) (*GitHubAppProvider, error) {
	if appID == "" {
		return nil, fmt.Errorf("github app credential: appID is required")
	}
	if installationID == "" {
		return nil, fmt.Errorf("github app credential: installationID is required")
	}
	if privateKeyPEM == "" {
		return nil, fmt.Errorf("github app credential: privateKeyPEM is required")
	}

	pemBytes, err := decodePEMValue(privateKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("github app credential: decode private key: %w", err)
	}

	key, err := parseRSAPrivateKey(pemBytes)
	if err != nil {
		return nil, fmt.Errorf("github app credential: parse private key: %w", err)
	}

	return &GitHubAppProvider{
		appID:          appID,
		installationID: installationID,
		privateKey:     key,
		apiBase:        "https://api.github.com",
		httpClient:     &http.Client{Timeout: 15 * time.Second},
	}, nil
}

// Token returns a valid GitHub installation access token, fetching a new one
// when the cache is empty or the cached token expires within 5 minutes.
func (p *GitHubAppProvider) Token(ctx context.Context) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.cached != "" && time.Now().Add(5*time.Minute).Before(p.expiresAt) {
		return p.cached, nil
	}

	token, expiresAt, err := p.fetchInstallationToken(ctx)
	if err != nil {
		return "", err
	}

	p.cached = token
	p.expiresAt = expiresAt
	log.Ctx(ctx).Info().Str("status", "refreshed").Time("expires_at", expiresAt).Msg("github app token refreshed")
	return token, nil
}

// fetchInstallationToken generates an app JWT and exchanges it for an
// installation access token from the GitHub API.
func (p *GitHubAppProvider) fetchInstallationToken(ctx context.Context) (string, time.Time, error) {
	appJWT, err := p.signAppJWT()
	if err != nil {
		return "", time.Time{}, fmt.Errorf("github app credential: sign jwt: %w", err)
	}

	url := fmt.Sprintf("%s/app/installations/%s/access_tokens", p.apiBase, p.installationID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, http.NoBody)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("github app credential: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+appJWT)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("github app credential: api request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("github app credential: read response: %w", err)
	}

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", time.Time{}, fmt.Errorf("github app credential: api returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var payload struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", time.Time{}, fmt.Errorf("github app credential: decode response: %w", err)
	}
	if payload.Token == "" {
		return "", time.Time{}, fmt.Errorf("github app credential: empty token in response")
	}

	expiresAt, err := time.Parse(time.RFC3339, payload.ExpiresAt)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("github app credential: parse expires_at %q: %w", payload.ExpiresAt, err)
	}

	return payload.Token, expiresAt, nil
}

// signAppJWT builds and signs a GitHub App JWT using RS256 with the standard
// library only (no external JWT dependency).
func (p *GitHubAppProvider) signAppJWT() (string, error) {
	now := time.Now()

	// Header
	headerJSON, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}

	// Claims: iat = now-60s, exp = now+9m (GitHub App max is 10 min)
	claimsJSON, err := json.Marshal(map[string]any{
		"iss": p.appID,
		"iat": now.Add(-60 * time.Second).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
	})
	if err != nil {
		return "", err
	}

	headerEnc := base64.RawURLEncoding.EncodeToString(headerJSON)
	claimsEnc := base64.RawURLEncoding.EncodeToString(claimsJSON)
	signingInput := headerEnc + "." + claimsEnc

	h := sha256.New()
	h.Write([]byte(signingInput))
	digest := h.Sum(nil)

	sig, err := rsa.SignPKCS1v15(rand.Reader, p.privateKey, crypto.SHA256, digest)
	if err != nil {
		return "", err
	}
	sigEnc := base64.RawURLEncoding.EncodeToString(sig)

	return signingInput + "." + sigEnc, nil
}

// decodePEMValue returns the raw PEM bytes from either a raw PEM value
// (starts with "-----") or a base64-encoded PEM value.
func decodePEMValue(value string) ([]byte, error) {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "-----") {
		return []byte(value), nil
	}
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		// Try RawStdEncoding (no padding) as a fallback.
		decoded, err = base64.RawStdEncoding.DecodeString(value)
		if err != nil {
			return nil, fmt.Errorf("not a PEM block and not valid base64: %w", err)
		}
	}
	return decoded, nil
}

// parseRSAPrivateKey decodes the first PEM block from pemBytes and parses it
// as either PKCS#1 or PKCS#8 RSA private key.
func parseRSAPrivateKey(pemBytes []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, fmt.Errorf("no PEM block found")
	}

	switch block.Type {
	case "RSA PRIVATE KEY":
		return x509.ParsePKCS1PrivateKey(block.Bytes)
	case "PRIVATE KEY":
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("PKCS#8 key is not RSA (got %T)", key)
		}
		return rsaKey, nil
	default:
		return nil, fmt.Errorf("unsupported PEM block type %q; expected RSA PRIVATE KEY or PRIVATE KEY", block.Type)
	}
}
