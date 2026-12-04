package api

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/phathdt/buller/internal/models"
)

// ListJobArtifacts returns all artifacts for a job.
// GET /api/jobs/:id/artifacts
func (s *Server) ListJobArtifacts(c fiber.Ctx) error {
	jobIDStr := c.Params("id")
	jobID, err := strconv.ParseInt(jobIDStr, 10, 64)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{
			"error": "invalid job ID",
		})
	}

	artifacts, err := s.db.Queries.ListArtifactsByJob(c.Context(), jobID)
	if err != nil {
		s.logger.Error().Err(err).Int64("job_id", jobID).Msg("failed to list artifacts")
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{
			"error": "failed to list artifacts",
		})
	}

	response := models.ListArtifactsResponse{
		Artifacts: make([]models.ArtifactResponse, len(artifacts)),
	}

	for i, a := range artifacts {
		var expiresAt *string
		if a.ExpiresAt.Valid {
			expiresAtStr := a.ExpiresAt.Time.Format(time.RFC3339)
			expiresAt = &expiresAtStr
		}

		response.Artifacts[i] = models.ArtifactResponse{
			ID:            a.ID,
			JobID:         a.JobID,
			WorkflowRunID: a.WorkflowRunID,
			Name:          a.Name,
			SizeBytes:     a.SizeBytes,
			CreatedAt:     a.CreatedAt.Time.Format(time.RFC3339),
			ExpiresAt:     expiresAt,
		}
	}

	return c.JSON(response)
}

// DownloadJobArtifact returns a presigned S3 URL or streams artifact.
// GET /api/jobs/:id/artifacts/:name
func (s *Server) DownloadJobArtifact(c fiber.Ctx) error {
	jobIDStr := c.Params("id")
	jobID, err := strconv.ParseInt(jobIDStr, 10, 64)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{
			"error": "invalid job ID",
		})
	}

	name := c.Params("name")
	if name == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{
			"error": "artifact name required",
		})
	}

	// Query artifact
	artifact, err := s.db.Queries.GetArtifact(c.Context(), sqlc.GetArtifactParams{
		JobID: jobID,
		Name:  name,
	})
	if err != nil {
		if err == pgx.ErrNoRows {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{
				"error": "artifact not found",
			})
		}
		s.logger.Error().Err(err).Int64("job_id", jobID).Str("name", name).Msg("failed to get artifact")
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{
			"error": "failed to get artifact",
		})
	}

	// Check if expired
	if artifact.ExpiresAt.Valid && artifact.ExpiresAt.Time.Before(time.Now()) {
		return c.Status(http.StatusGone).JSON(fiber.Map{
			"error": "artifact expired",
		})
	}

	// Generate presigned URL (15 minutes TTL)
	url, err := s.artifactStorage.PresignedURL(c.Context(), artifact.S3Key, 15*time.Minute)
	if err != nil {
		s.logger.Error().Err(err).Str("s3_key", artifact.S3Key).Msg("failed to generate presigned URL")
		// Fallback: stream from S3
		return s.streamArtifact(c, artifact)
	}

	// Redirect to presigned URL
	return c.Redirect().Status(http.StatusFound).To(url)
}

// streamArtifact proxies artifact download from S3 (fallback if presigned URL fails).
func (s *Server) streamArtifact(c fiber.Ctx, artifact sqlc.Artifact) error {
	rc, err := s.artifactStorage.Download(c.Context(), artifact.S3Key)
	if err != nil {
		s.logger.Error().Err(err).Str("s3_key", artifact.S3Key).Msg("failed to download from S3")
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{
			"error": "failed to download artifact",
		})
	}
	defer rc.Close()

	c.Set("Content-Type", "application/gzip")
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.tar.gz"`, artifact.Name))
	c.Set("Content-Length", strconv.FormatInt(artifact.SizeBytes, 10))

	return c.SendStream(rc)
}
