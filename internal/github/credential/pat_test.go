package credential

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPATProvider_ReturnsConfiguredToken(t *testing.T) {
	p := NewPATProvider("ghp_test")
	tok, err := p.Token(context.Background())
	require.NoError(t, err)
	require.Equal(t, "ghp_test", tok)
}

func TestPATProvider_EmptyTokenFails(t *testing.T) {
	p := NewPATProvider("")
	_, err := p.Token(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "no PAT configured")
}

func TestPATProvider_SatisfiesProviderInterface(t *testing.T) {
	var _ Provider = NewPATProvider("ghp_test")
}
