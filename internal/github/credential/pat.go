package credential

import (
	"context"
	"fmt"
)

// PATProvider serves a static GitHub Personal Access Token. The token is set
// once at construction from the Edge Gateway environment and has no expiry:
// providers that mint short-lived credentials return a zero ExpiresAt.
type PATProvider struct {
	token string
}

// NewPATProvider returns a Provider backed by the given static PAT. An empty
// token is accepted so the Edge Gateway can start before credentials are
// configured; Token reports an error when it is actually requested.
func NewPATProvider(token string) *PATProvider {
	return &PATProvider{token: token}
}

// Token returns the configured PAT. It fails when no token was configured so
// callers fail loudly instead of authenticating git operations anonymously.
func (p *PATProvider) Token(_ context.Context) (string, error) {
	if p.token == "" {
		return "", fmt.Errorf("github credential: no PAT configured")
	}
	return p.token, nil
}
