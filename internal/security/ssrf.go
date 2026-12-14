// Package security provides network-level and input-level protection for the
// Edge Gateway: SSRF prevention, per-token rate limiting, tool argument
// validation, and structured audit logging.
package security

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
)

// blockedCIDRs lists address ranges that must never be contacted as upstream
// targets. These cover RFC-1918 private space, loopback, link-local, IPv6
// unique-local, and the shared carrier-grade NAT range.
var blockedCIDRs []*net.IPNet

// blockedHostnames lists hostnames that resolve to cloud metadata endpoints
// and must be rejected regardless of their resolved IP.
var blockedHostnames = []string{
	"metadata.google.internal",
	"169.254.169.254",
}

func init() {
	cidrs := []string{
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"127.0.0.0/8",
		"169.254.0.0/16", // link-local / AWS metadata
		"::1/128",
		"fc00::/7",        // IPv6 unique-local
		"100.64.0.0/10",   // shared address space (RFC 6598)
		"fd00:ec2::/32",   // AWS IPv6 metadata
	}
	for _, cidr := range cidrs {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			panic(fmt.Sprintf("security: invalid built-in CIDR %q: %v", cidr, err))
		}
		blockedCIDRs = append(blockedCIDRs, network)
	}
}

// SSRFGuard validates upstream URLs before they are used as proxy targets.
// When AllowLocalhost is true, the loopback (127.0.0.0/8 and ::1) check is
// skipped — intended for development and testing only. Set via
// EDGE_ALLOW_LOCALHOST=true.
type SSRFGuard struct {
	AllowLocalhost bool
	// resolver is used in tests to inject a fake lookup; nil means net.LookupHost.
	resolver func(host string) ([]string, error)
}

// NewSSRFGuard creates an SSRFGuard, reading AllowLocalhost from the
// EDGE_ALLOW_LOCALHOST environment variable.
func NewSSRFGuard() *SSRFGuard {
	return &SSRFGuard{
		AllowLocalhost: os.Getenv("EDGE_ALLOW_LOCALHOST") == "true",
	}
}

// newSSRFGuardWithResolver creates an SSRFGuard with a custom DNS resolver —
// package-private so tests can inject a stub without real network calls.
func newSSRFGuardWithResolver(allowLocalhost bool, resolver func(string) ([]string, error)) *SSRFGuard {
	return &SSRFGuard{AllowLocalhost: allowLocalhost, resolver: resolver}
}

// Check validates that rawURL is safe to use as an upstream proxy target.
// It rejects:
//   - URLs whose host is a blocked hostname (cloud metadata endpoints)
//   - URLs whose host parses as a blocked IP directly
//   - URLs whose hostname resolves to any IP in a blocked CIDR
//
// The returned error is safe to log but must not be forwarded verbatim to
// clients — callers should return a generic "upstream not allowed" message
// and log the full error internally.
func (g *SSRFGuard) Check(rawURL *url.URL) error {
	host := rawURL.Hostname() // strips port
	if host == "" {
		return fmt.Errorf("ssrf: empty host in upstream URL")
	}

	// Reject known metadata hostnames before any IP resolution.
	if g.isBlockedHostname(host) {
		return fmt.Errorf("ssrf: blocked metadata endpoint %q", host)
	}

	// If the host is a bare IP, check it immediately without a DNS lookup.
	if ip := net.ParseIP(host); ip != nil {
		return g.checkIP(ip)
	}

	// Hostname — resolve and check every returned address.
	addrs, err := g.lookup(host)
	if err != nil {
		// Treat unresolvable hosts as blocked; better to fail closed.
		return fmt.Errorf("ssrf: failed to resolve host %q: %w", host, err)
	}
	for _, addr := range addrs {
		ip := net.ParseIP(addr)
		if ip == nil {
			continue
		}
		if err := g.checkIP(ip); err != nil {
			return err
		}
	}
	return nil
}

func (g *SSRFGuard) isBlockedHostname(host string) bool {
	return slices.Contains(blockedHostnames, strings.ToLower(host))
}

// checkIP returns an error if ip falls in a blocked CIDR, respecting the
// AllowLocalhost flag for loopback ranges.
func (g *SSRFGuard) checkIP(ip net.IP) error {
	for _, network := range blockedCIDRs {
		if !network.Contains(ip) {
			continue
		}
		// If the caller explicitly allows localhost (dev/test), skip loopback.
		if g.AllowLocalhost && isLoopback(ip) {
			continue
		}
		return fmt.Errorf("ssrf: blocked IP address in range %s", network)
	}
	return nil
}

func isLoopback(ip net.IP) bool {
	return ip.IsLoopback()
}

func (g *SSRFGuard) lookup(host string) ([]string, error) {
	if g.resolver != nil {
		return g.resolver(host)
	}
	return net.LookupHost(host)
}
