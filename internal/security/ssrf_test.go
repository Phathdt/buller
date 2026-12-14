package security

import (
	"net"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

// stubResolver returns a fixed set of IPs without touching DNS.
func stubResolver(addrs ...string) func(string) ([]string, error) {
	return func(_ string) ([]string, error) { return addrs, nil }
}

func parseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	require.NoError(t, err)
	return u
}

func TestSSRFGuard_PublicIPAllowed(t *testing.T) {
	g := NewSSRFGuard()
	err := g.Check(parseURL(t, "https://1.1.1.1/v1/messages"))
	require.NoError(t, err)
}

func TestSSRFGuard_PublicHostnameAllowed(t *testing.T) {
	g := newSSRFGuardWithResolver(false, stubResolver("1.1.1.1"))
	err := g.Check(parseURL(t, "https://api.anthropic.com/v1/messages"))
	require.NoError(t, err)
}

func TestSSRFGuard_RFC1918_10_Blocked(t *testing.T) {
	g := NewSSRFGuard()
	err := g.Check(parseURL(t, "http://10.0.0.1/secret"))
	require.Error(t, err)
}

func TestSSRFGuard_RFC1918_172_Blocked(t *testing.T) {
	g := NewSSRFGuard()
	err := g.Check(parseURL(t, "http://172.16.0.1/secret"))
	require.Error(t, err)
}

func TestSSRFGuard_RFC1918_192_168_Blocked(t *testing.T) {
	g := NewSSRFGuard()
	err := g.Check(parseURL(t, "http://192.168.1.1/secret"))
	require.Error(t, err)
}

func TestSSRFGuard_Loopback_Blocked(t *testing.T) {
	g := NewSSRFGuard()
	err := g.Check(parseURL(t, "http://127.0.0.1/"))
	require.Error(t, err)
}

func TestSSRFGuard_LoopbackAllowedWithFlag(t *testing.T) {
	g := &SSRFGuard{AllowLocalhost: true}
	err := g.Check(parseURL(t, "http://127.0.0.1/"))
	require.NoError(t, err)
}

func TestSSRFGuard_LinkLocal_Blocked(t *testing.T) {
	g := NewSSRFGuard()
	err := g.Check(parseURL(t, "http://169.254.169.254/latest/meta-data/"))
	require.Error(t, err)
}

func TestSSRFGuard_MetadataHostname_Blocked(t *testing.T) {
	g := NewSSRFGuard()
	err := g.Check(parseURL(t, "http://metadata.google.internal/computeMetadata/v1/"))
	require.Error(t, err)
}

func TestSSRFGuard_IPv6Loopback_Blocked(t *testing.T) {
	g := NewSSRFGuard()
	err := g.Check(parseURL(t, "http://[::1]/"))
	require.Error(t, err)
}

func TestSSRFGuard_IPv6UniqueLocal_Blocked(t *testing.T) {
	g := NewSSRFGuard()
	err := g.Check(parseURL(t, "http://[fc00::1]/"))
	require.Error(t, err)
}

func TestSSRFGuard_SharedAddressSpace_Blocked(t *testing.T) {
	g := NewSSRFGuard()
	err := g.Check(parseURL(t, "http://100.64.0.1/"))
	require.Error(t, err)
}

func TestSSRFGuard_HostnameResolvesToPrivate_Blocked(t *testing.T) {
	g := newSSRFGuardWithResolver(false, stubResolver("192.168.0.100"))
	err := g.Check(parseURL(t, "https://internal.corp/api"))
	require.Error(t, err)
}

func TestSSRFGuard_EmptyHost_Blocked(t *testing.T) {
	g := NewSSRFGuard()
	// Construct a URL without a host rather than relying on Parse stripping it.
	u := &url.URL{Scheme: "https", Host: ""}
	err := g.Check(u)
	require.Error(t, err)
}

func TestSSRFGuard_UnresolvableHost_Blocked(t *testing.T) {
	g := newSSRFGuardWithResolver(false, func(_ string) ([]string, error) {
		return nil, &net.DNSError{Err: "no such host", Name: "nxdomain.invalid", IsNotFound: true}
	})
	err := g.Check(parseURL(t, "https://nxdomain.invalid/"))
	require.Error(t, err)
}
