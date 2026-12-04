package storage

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// Test with mock S3 client or integration test against MinIO
func TestS3Backend_UploadDownload(t *testing.T) {
	// Skip if no S3 endpoint configured
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	backend, err := NewS3Backend(S3Config{
		Bucket:    "test-bucket",
		Region:    "us-east-1",
		Endpoint:  "http://localhost:9000",
		AccessKey: "minioadmin",
		SecretKey: "minioadmin",
	}, zerolog.Nop())
	if err != nil {
		t.Fatalf("NewS3Backend: %v", err)
	}

	ctx := context.Background()
	key := "test/artifact.tar.gz"
	content := []byte("test artifact data")

	// Upload
	if err := backend.Upload(ctx, key, bytes.NewReader(content), int64(len(content))); err != nil {
		t.Fatalf("Upload: %v", err)
	}

	// Download
	rc, err := backend.Download(ctx, key)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	defer rc.Close()

	downloaded, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if !bytes.Equal(downloaded, content) {
		t.Errorf("content mismatch: got %q, want %q", downloaded, content)
	}

	// Presigned URL
	url, err := backend.PresignedURL(ctx, key, 15*time.Minute)
	if err != nil {
		t.Fatalf("PresignedURL: %v", err)
	}
	if url == "" {
		t.Error("presigned URL is empty")
	}

	// Delete
	if err := backend.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
}
