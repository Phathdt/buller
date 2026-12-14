// Package credential supplies GitHub credentials to Edge Gateway consumers.
// The Edge Gateway is the single owner of GitHub credentials; runners and job
// containers never read them from their own environment.
package credential

import "context"

// Provider supplies a GitHub credential valid at the time of the call.
// Callers must not cache the returned token beyond one operation.
type Provider interface {
	Token(ctx context.Context) (string, error)
}
