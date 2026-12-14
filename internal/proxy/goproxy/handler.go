// Package goproxy implements the GOPROXY protocol (list, info, mod, zip) on
// behalf of job containers.  Public module requests are forwarded verbatim to
// an upstream proxy such as proxy.golang.org; module paths matching a private
// prefix are fetched from GitHub with credential injection so the GitHub token
// never leaves the Edge Gateway.
package goproxy

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/phathdt/buller/internal/github/credential"
	"github.com/rs/zerolog"
)

// Config holds the runtime parameters for the Go module proxy handler.
type Config struct {
	// UpstreamProxy is the base URL of the public Go module proxy used for
	// non-private module paths, e.g. "https://proxy.golang.org".
	UpstreamProxy string
	// PrivatePrefixes is the parsed GO_PRIVATE_MODULES list.  Module paths
	// with one of these prefixes are fetched from GitHub with credentials.
	PrivatePrefixes []string
	// GitHubCred supplies the GitHub bearer token for private module fetches.
	// A nil provider makes every private-path request fail with 502.
	GitHubCred credential.Provider
	// HTTPClient is used for all upstream fetches.  A nil value causes the
	// handler to use a default client with a 60 s timeout (zip fetches are
	// slow).
	HTTPClient *http.Client
	// Logger receives error diagnostics.  The zero logger discards output.
	Logger zerolog.Logger
}

const (
	// defaultUpstreamProxy is used when Config.UpstreamProxy is empty.
	defaultUpstreamProxy = "https://proxy.golang.org"

	// maxZipBytes caps how much of a GitHub zipball the handler materializes
	// in memory while rewriting the archive layout.  Oversized modules get a
	// 502 rather than exhausting Edge Gateway memory.
	maxZipBytes = 256 << 20

	// githubAPIBase and githubRawBase are overridable via Config for tests.
	githubAPIBase = "https://api.github.com"
	githubRawBase = "https://raw.githubusercontent.com"
)

// apiBaseOverride / rawBaseOverride allow tests to point the private-module
// fetches at a local httptest server.  They are package-level because the
// GitHub endpoints are constructed from static hosts; the overrides are only
// set from tests in the same package.
var (
	apiBaseOverride string
	rawBaseOverride string
)

// atVMarker separates the module path from the versioned file portion of a
// GOPROXY request path.
const atVMarker = "/@v/"

// NewHandler returns a Fiber handler that serves the four GOPROXY protocol
// endpoints under /goproxy/.
func NewHandler(cfg Config) fiber.Handler {
	if cfg.UpstreamProxy == "" {
		cfg.UpstreamProxy = defaultUpstreamProxy
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 60 * time.Second}
	}

	return func(c fiber.Ctx) error {
		// Strip the /goproxy/ prefix from the request path.  The module path
		// portion may be uppercase-escaped (e.g. "!azure"), which must be
		// decoded before prefix matching against GO_PRIVATE_MODULES.
		raw := strings.TrimPrefix(c.Path(), "/goproxy")
		raw = strings.TrimLeft(raw, "/")

		idx := strings.Index(raw, atVMarker)
		if idx <= 0 {
			// No @v marker: not a protocol endpoint.  The go tool treats 404
			// as "not found, fall through to direct".
			return c.SendStatus(fiber.StatusNotFound)
		}
		modulePath, err := unescapePath(raw[:idx])
		if err != nil {
			return c.SendStatus(fiber.StatusNotFound)
		}
		rest := raw[idx+len(atVMarker):]

		if isPrivateModule(modulePath, cfg.PrivatePrefixes) {
			return servePrivate(c, cfg, modulePath, rest)
		}
		return servePublic(c, cfg, raw)
	}
}

// servePublic forwards the request path verbatim to the upstream proxy and
// copies the response through without credential injection.
func servePublic(c fiber.Ctx, cfg Config, rawPath string) error {
	upstreamURL := cfg.UpstreamProxy + "/" + rawPath
	req, err := http.NewRequestWithContext(c.Context(), http.MethodGet, upstreamURL, nil)
	if err != nil {
		return c.SendStatus(fiber.StatusInternalServerError)
	}

	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return c.SendStatus(fiber.StatusBadGateway)
	}
	defer resp.Body.Close()

	return copyUpstreamResponse(c, resp)
}

// servePrivate dispatches the versioned endpoints (list, .info, .mod, .zip)
// for a module whose path matched a private prefix.
func servePrivate(c fiber.Ctx, cfg Config, modulePath, rest string) error {
	if cfg.GitHubCred == nil {
		return c.SendStatus(fiber.StatusBadGateway)
	}

	switch {
	case rest == "list":
		return servePrivateList(c, cfg, modulePath)
	case strings.HasSuffix(rest, ".info"):
		version := strings.TrimSuffix(rest, ".info")
		return c.Type("json", "").SendString(fmt.Sprintf("{\"Version\":%q}\n", version))
	case strings.HasSuffix(rest, ".mod"):
		version := strings.TrimSuffix(rest, ".mod")
		return servePrivateMod(c, cfg, modulePath, version)
	case strings.HasSuffix(rest, ".zip"):
		version := strings.TrimSuffix(rest, ".zip")
		return servePrivateZip(c, cfg, modulePath, version)
	default:
		return c.SendStatus(fiber.StatusNotFound)
	}
}

// servePrivateList serves the version list from GitHub tags.  GitHub has no
// native "list module versions" API, so tags with a semver-like shape are
// mapped one-to-one onto versions.
func servePrivateList(c fiber.Ctx, cfg Config, modulePath string) error {
	owner, repo, err := githubRepoFromModule(modulePath)
	if err != nil {
		return c.SendStatus(fiber.StatusNotFound)
	}

	tags, err := fetchGitHubTags(c.Context(), cfg, owner, repo)
	if err != nil {
		return c.SendStatus(fiber.StatusBadGateway)
	}

	versions := make([]string, 0, len(tags))
	for _, tag := range tags {
		if isSemverLike(tag) {
			versions = append(versions, tag)
		}
	}
	if len(versions) == 0 {
		return c.SendStatus(fiber.StatusNotFound)
	}
	sort.Strings(versions)

	var b strings.Builder
	for _, v := range versions {
		b.WriteString(v)
		b.WriteByte('\n')
	}
	return c.Type("text", "").SendString(b.String())
}

// servePrivateMod serves the go.mod file content at the requested version tag.
func servePrivateMod(c fiber.Ctx, cfg Config, modulePath, version string) error {
	owner, repo, err := githubRepoFromModule(modulePath)
	if err != nil {
		return c.SendStatus(fiber.StatusNotFound)
	}

	body, status, err := fetchGitHubFile(c.Context(), cfg, owner, repo, version, "go.mod")
	if err != nil {
		return c.SendStatus(fiber.StatusBadGateway)
	}
	if status == http.StatusNotFound {
		return c.SendStatus(fiber.StatusNotFound)
	}
	if status != http.StatusOK {
		return c.SendStatus(fiber.StatusBadGateway)
	}
	return c.Type("text", "").Send(body)
}

// servePrivateZip fetches the repository zipball for the requested version
// and rewrites it into the GOPROXY module zip layout before serving it.
func servePrivateZip(c fiber.Ctx, cfg Config, modulePath, version string) error {
	owner, repo, err := githubRepoFromModule(modulePath)
	if err != nil {
		return c.SendStatus(fiber.StatusNotFound)
	}

	ball, err := fetchGitHubZipball(c.Context(), cfg, owner, repo, version)
	if err != nil {
		return c.SendStatus(fiber.StatusBadGateway)
	}
	rewritten, err := rewriteZipToProxyLayout(ball, modulePath, version, maxZipBytes)
	if err != nil {
		cfg.Logger.Error().Err(err).Str("module", modulePath).Str("version", version).
			Msg("goproxy: zip rewrite failed")
		return c.SendStatus(fiber.StatusBadGateway)
	}

	c.Set(fiber.HeaderContentType, "application/zip")
	c.Set(fiber.HeaderContentLength, fmt.Sprintf("%d", len(rewritten)))
	return c.Status(fiber.StatusOK).Send(rewritten)
}

// copyUpstreamResponse copies an upstream HTTP response's status, headers, and
// body onto the Fiber response.
func copyUpstreamResponse(c fiber.Ctx, resp *http.Response) error {
	c.Status(resp.StatusCode)
	for name, values := range resp.Header {
		if strings.EqualFold(name, "Transfer-Encoding") || strings.EqualFold(name, "Content-Length") {
			continue
		}
		for _, v := range values {
			c.Set(name, v)
		}
	}
	if _, err := io.Copy(c.Response().BodyWriter(), resp.Body); err != nil {
		return nil
	}
	return nil
}

// isPrivateModule reports whether modulePath matches any configured private
// prefix.  Matching is a case-insensitive path-segment prefix match.
func isPrivateModule(modulePath string, prefixes []string) bool {
	for _, p := range prefixes {
		if p == "" {
			continue
		}
		if pathHasPrefix(modulePath, p) {
			return true
		}
	}
	return false
}

// pathHasPrefix reports whether the slash-separated path starts with the
// slash-separated prefix, compared segment-wise and case-insensitively.
func pathHasPrefix(p, prefix string) bool {
	ps := strings.Split(strings.Trim(p, "/"), "/")
	qs := strings.Split(strings.Trim(prefix, "/"), "/")
	if len(ps) < len(qs) {
		return false
	}
	for i, seg := range qs {
		if !strings.EqualFold(ps[i], seg) {
			return false
		}
	}
	return true
}

// githubRepoFromModule extracts the GitHub owner and repository from a
// github.com module path such as "github.com/owner/repo/subdir".
func githubRepoFromModule(modulePath string) (owner, repo string, err error) {
	parts := strings.Split(modulePath, "/")
	if len(parts) < 3 || parts[0] != "github.com" {
		return "", "", fmt.Errorf("module %q is not a github.com path", modulePath)
	}
	return parts[1], parts[2], nil
}

// fetchGitHubTags lists repository tags from the GitHub API with credential
// injection.  Only the first page is fetched; CI-volume tag listings fit well
// within a single page.
func fetchGitHubTags(ctx context.Context, cfg Config, owner, repo string) ([]string, error) {
	base := githubAPIBase
	if apiBaseOverride != "" {
		base = apiBaseOverride
	}
	url := fmt.Sprintf("%s/repos/%s/%s/tags", base, owner, repo)

	body, status, err := githubGet(ctx, cfg, url)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("github tags endpoint returned status %d", status)
	}

	var tags []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body, &tags); err != nil {
		return nil, fmt.Errorf("decode github tags response: %w", err)
	}
	names := make([]string, 0, len(tags))
	for _, t := range tags {
		names = append(names, t.Name)
	}
	return names, nil
}

// fetchGitHubFile retrieves a single file content at a given tag from the raw
// content host with credential injection.
func fetchGitHubFile(ctx context.Context, cfg Config, owner, repo, tag, filePath string) ([]byte, int, error) {
	base := githubRawBase
	if rawBaseOverride != "" {
		base = rawBaseOverride
	}
	url := fmt.Sprintf("%s/%s/%s/%s/%s", base, owner, repo, tag, filePath)
	return githubGet(ctx, cfg, url)
}

// fetchGitHubZipball downloads the repository zipball for a tag with
// credential injection, following GitHub's redirect to the CDN.
func fetchGitHubZipball(ctx context.Context, cfg Config, owner, repo, tag string) ([]byte, error) {
	base := githubAPIBase
	if apiBaseOverride != "" {
		base = apiBaseOverride
	}
	url := fmt.Sprintf("%s/repos/%s/%s/zipball/%s", base, owner, repo, tag)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("build zipball request: %w", err)
	}
	if err := authorize(ctx, cfg, req); err != nil {
		return nil, err
	}

	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call zipball endpoint: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("zipball endpoint returned status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxZipBytes+1))
}

// githubGet performs an authenticated GET against a GitHub endpoint and
// returns the body bytes plus the HTTP status code.
func githubGet(ctx context.Context, cfg Config, url string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("build github request: %w", err)
	}
	if err := authorize(ctx, cfg, req); err != nil {
		return nil, 0, err
	}

	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("call github endpoint: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("read github response: %w", err)
	}
	return body, resp.StatusCode, nil
}

// authorize attaches the GitHub bearer credential to a request.  The token
// value is never logged or returned.
func authorize(ctx context.Context, cfg Config, req *http.Request) error {
	tok, err := cfg.GitHubCred.Token(ctx)
	if err != nil {
		return fmt.Errorf("github credential unavailable: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "buller-edge-goproxy")
	return nil
}

// rewriteZipToProxyLayout converts a GitHub repository zipball into the
// GOPROXY module zip layout.  GitHub zip entries carry a "<owner>-<repo>-<sha>/"
// root directory; the GOPROXY layout requires every entry to sit under
// "<module>@<version>/".  The rewrite drops directory entries, remaps file
// entry names, and validates that the resulting archive stays within cap
// bytes.  The output archive is materialized in memory with a size cap so a
// runaway upstream cannot exhaust Edge Gateway memory.
func rewriteZipToProxyLayout(ball []byte, modulePath, version string, capBytes int64) ([]byte, error) {
	if int64(len(ball)) > capBytes {
		return nil, errors.New("zipball exceeds size cap")
	}

	reader, err := zip.NewReader(bytes.NewReader(ball), int64(len(ball)))
	if err != nil {
		return nil, fmt.Errorf("open zipball: %w", err)
	}

	prefix := escapePath(modulePath) + "@" + version + "/"
	out := new(bytes.Buffer)
	w := zip.NewWriter(out)

	for _, f := range reader.File {
		if strings.HasSuffix(f.Name, "/") {
			continue // directory entries are not part of the module layout
		}
		trimmed := trimZipRoot(f.Name)
		if trimmed == "" {
			continue
		}
		entryName := prefix + trimmed

		src, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("open zipball entry %q: %w", f.Name, err)
		}
		content, readErr := io.ReadAll(io.LimitReader(src, capBytes+1))
		closeErr := src.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read zipball entry %q: %w", f.Name, readErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close zipball entry %q: %w", f.Name, closeErr)
		}
		if int64(len(content)) > capBytes {
			return nil, errors.New("zipball entry exceeds size cap")
		}

		dst, err := w.Create(entryName)
		if err != nil {
			return nil, fmt.Errorf("create zip entry %q: %w", entryName, err)
		}
		if _, err := dst.Write(content); err != nil {
			return nil, fmt.Errorf("write zip entry %q: %w", entryName, err)
		}
	}

	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("finalize rewritten zip: %w", err)
	}
	result := out.Bytes()
	if int64(len(result)) > capBytes {
		return nil, errors.New("rewritten zip exceeds size cap")
	}
	return result, nil
}

// trimZipRoot strips the GitHub zipball root directory segment (everything
// up to and including the first slash) from an entry name.
func trimZipRoot(name string) string {
	if _, rest, ok := strings.Cut(name, "/"); ok {
		return rest
	}
	return ""
}

// escapePath encodes a module path for use in GOPROXY URLs and zip entry
// prefixes: every uppercase letter is rendered as "!x" where x is the lowercase
// letter, per the module path escaping rules.
func escapePath(p string) string {
	var b strings.Builder
	for _, r := range p {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('!')
			b.WriteRune(r - 'A' + 'a')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// unescapePath decodes the "!x" uppercase escaping used in GOPROXY module
// paths back into the module path.
func unescapePath(p string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] == '!' {
			if i+1 >= len(p) {
				return "", errors.New("invalid escape sequence in module path")
			}
			next := p[i+1]
			if next < 'a' || next > 'z' {
				return "", errors.New("invalid escape sequence in module path")
			}
			b.WriteByte(next - 'a' + 'A')
			i++
			continue
		}
		b.WriteByte(p[i])
	}
	return b.String(), nil
}

// isSemverLike reports whether a tag name resembles a semantic version tag
// (e.g. "v1.2.3", "v1.2.3-rc1").
func isSemverLike(tag string) bool {
	if !strings.HasPrefix(tag, "v") {
		return false
	}
	rest := tag[1:]
	dots := strings.Count(rest, ".")
	return dots >= 1 && rest[0] >= '0' && rest[0] <= '9'
}
