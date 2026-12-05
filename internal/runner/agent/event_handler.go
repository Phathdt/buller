package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/phathdt/buller/internal/storage"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/rs/zerolog"
)

// EventHandler processes structured events from agent container
type EventHandler struct {
	db              *database.DB
	s3Client        storage.ArtifactBackend
	jobID           int64
	workflowRunID   int64
	workspaceDir    string
	logger          zerolog.Logger
	retentionDays   int
	uploadedArtifacts map[string]bool // Track uploaded paths to avoid duplicates
}

// NewEventHandler creates a new event handler
func NewEventHandler(
	db *database.DB,
	s3Client storage.ArtifactBackend,
	jobID int64,
	workflowRunID int64,
	workspaceDir string,
	retentionDays int,
	logger zerolog.Logger,
) *EventHandler {
	return &EventHandler{
		db:                db,
		s3Client:          s3Client,
		jobID:             jobID,
		workflowRunID:     workflowRunID,
		workspaceDir:      workspaceDir,
		retentionDays:     retentionDays,
		logger:            logger.With().Int64("job_id", jobID).Str("component", "event_handler").Logger(),
		uploadedArtifacts: make(map[string]bool),
	}
}

// FileCreatedEvent represents a file_created event from agent
type FileCreatedEvent struct {
	Type string `json:"type"`
	Path string `json:"path"`
}

// HandleEvent processes a single event
func (h *EventHandler) HandleEvent(ctx context.Context, eventLine string) error {
	// Parse event JSON
	var event FileCreatedEvent
	if err := json.Unmarshal([]byte(eventLine), &event); err != nil {
		return fmt.Errorf("parse event JSON: %w", err)
	}

	switch event.Type {
	case "file_created":
		return h.handleFileCreated(ctx, event.Path)
	default:
		h.logger.Debug().Str("event_type", event.Type).Msg("unknown event type, ignoring")
		return nil
	}
}

// handleFileCreated uploads a created file as artifact
func (h *EventHandler) handleFileCreated(ctx context.Context, filePath string) error {
	// Check if already uploaded
	if h.uploadedArtifacts[filePath] {
		h.logger.Debug().Str("path", filePath).Msg("artifact already uploaded, skipping")
		return nil
	}

	h.logger.Info().Str("path", filePath).Msg("handling file_created event")

	// Build full file path
	fullPath := filepath.Join(h.workspaceDir, filePath)

	// Check if file exists
	fileInfo, err := os.Stat(fullPath)
	if err != nil {
		return fmt.Errorf("stat file: %w", err)
	}

	// Check file size (skip if too large, e.g., > 100MB)
	const maxArtifactSize = 100 * 1024 * 1024 // 100MB
	if fileInfo.Size() > maxArtifactSize {
		h.logger.Warn().
			Str("path", filePath).
			Int64("size_bytes", fileInfo.Size()).
			Msg("file too large for artifact upload, skipping")
		return nil
	}

	// Open file
	file, err := os.Open(fullPath)
	if err != nil {
		return fmt.Errorf("open file: %w", err)
	}
	defer file.Close()

	// Upload to S3: artifacts/{workflow_run_id}/{job_id}/{path}
	s3Key := fmt.Sprintf("artifacts/%d/%d/%s", h.workflowRunID, h.jobID, filePath)

	h.logger.Info().
		Str("path", filePath).
		Str("s3_key", s3Key).
		Int64("size_bytes", fileInfo.Size()).
		Msg("uploading artifact to S3")

	if err := h.s3Client.Upload(ctx, s3Key, file, fileInfo.Size()); err != nil {
		// Log but don't fail the job
		h.logger.Error().
			Err(err).
			Str("path", filePath).
			Str("s3_key", s3Key).
			Msg("failed to upload artifact to S3")
		return fmt.Errorf("upload to S3: %w", err)
	}

	// Calculate expiry
	expiresAt := pgtype.Timestamptz{
		Time:  time.Now().Add(time.Duration(h.retentionDays) * 24 * time.Hour),
		Valid: true,
	}

	// Insert artifact record into database
	_, err = h.db.Queries.InsertArtifact(ctx, sqlc.InsertArtifactParams{
		JobID:         h.jobID,
		WorkflowRunID: &h.workflowRunID,
		Name:          filepath.Base(filePath),
		S3Key:         s3Key,
		SizeBytes:     fileInfo.Size(),
		ExpiresAt:     expiresAt,
	})
	if err != nil {
		h.logger.Error().
			Err(err).
			Str("path", filePath).
			Msg("failed to insert artifact record")
		return fmt.Errorf("insert artifact record: %w", err)
	}

	// Mark as uploaded
	h.uploadedArtifacts[filePath] = true

	h.logger.Info().
		Str("path", filePath).
		Str("s3_key", s3Key).
		Str("expires_at", expiresAt.Time.Format(time.RFC3339)).
		Msg("artifact uploaded successfully")

	return nil
}

// getContentType determines content type from file extension
func getContentType(filePath string) string {
	ext := filepath.Ext(filePath)
	switch ext {
	case ".md", ".markdown":
		return "text/markdown"
	case ".txt":
		return "text/plain"
	case ".json":
		return "application/json"
	case ".yaml", ".yml":
		return "application/yaml"
	case ".go":
		return "text/x-go"
	case ".ts":
		return "text/typescript"
	case ".js":
		return "text/javascript"
	case ".py":
		return "text/x-python"
	default:
		return "application/octet-stream"
	}
}
