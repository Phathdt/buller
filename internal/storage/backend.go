package storage

import (
	"context"
	"io"
	"time"
)

// ArtifactBackend abstracts artifact storage (S3-compatible services like Floci, AWS S3, etc.)
type ArtifactBackend interface {
	// Upload stores an artifact. key format: jobs/<jobID>/<name>.tar.gz
	Upload(ctx context.Context, key string, reader io.Reader, size int64) error

	// Download retrieves an artifact as a ReadCloser. Caller must close.
	Download(ctx context.Context, key string) (io.ReadCloser, error)

	// PresignedURL generates a time-limited signed URL for direct download.
	// ttl typically 15 minutes for browser downloads.
	PresignedURL(ctx context.Context, key string, ttl time.Duration) (string, error)

	// Delete removes an artifact (retention cleanup).
	Delete(ctx context.Context, key string) error
}
