package api

import (
	"database/sql"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/sse"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
)

// StreamLogsHandler handles GET /api/jobs/:id/logs/stream (SSE)
func (s *Server) StreamLogsHandler(c fiber.Ctx) error {
	jobIDStr := c.Params("id")
	jobID, err := strconv.ParseInt(jobIDStr, 10, 64)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid job ID"})
	}

	// Verify job exists
	job, err := s.db.Queries.GetJob(c.Context(), jobID)
	if err != nil {
		if err == sql.ErrNoRows {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Job not found"})
		}
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to get job"})
	}

	// Create SSE handler
	handler := sse.New(sse.Config{
		Handler: func(c fiber.Ctx, stream *sse.Stream) error {
			// Get initial logs
			sqlcLogs, err := s.db.Queries.GetLogs(c.Context(), jobID)
			if err != nil {
				s.logger.Error().Err(err).Int64("job_id", jobID).Msg("Failed to get initial logs")
				return err
			}

			// Send initial logs
			for _, sqlcLog := range sqlcLogs {
				log := database.ToInternalJobLog(sqlcLog)
				if err := stream.Event(sse.Event{Data: log}); err != nil {
					return err
				}
			}

			// Track last seen timestamp
			lastTimestamp := time.Now()
			if len(sqlcLogs) > 0 {
				lastTimestamp = sqlcLogs[len(sqlcLogs)-1].Timestamp.Time
			}

			// Poll for new logs until job completes
			ticker := time.NewTicker(500 * time.Millisecond)
			defer ticker.Stop()

			for {
				select {
				case <-stream.Context().Done():
					return nil
				case <-ticker.C:
					// Check job status
					currentJob, err := s.db.Queries.GetJob(c.Context(), jobID)
					if err != nil {
						return err
					}

					// Get new logs since last timestamp
					newLogs, err := s.db.Queries.GetLatestLogs(c.Context(), sqlc.GetLatestLogsParams{
						JobID:     jobID,
						Timestamp: database.TimeToPgTimestamp(lastTimestamp),
					})
					if err != nil {
						s.logger.Error().Err(err).Msg("Failed to get latest logs")
						continue
					}

					// Send new logs
					for _, sqlcLog := range newLogs {
						log := database.ToInternalJobLog(sqlcLog)
						if err := stream.Event(sse.Event{Data: log}); err != nil {
							return err
						}

						logTime := sqlcLog.Timestamp.Time
						if logTime.After(lastTimestamp) {
							lastTimestamp = logTime
						}
					}

					// If job is completed, send completion event and close stream
					if currentJob.Status == "success" || currentJob.Status == "failure" {
						stream.Event(sse.Event{
							Data: fiber.Map{
								"type":   "complete",
								"status": job.Status,
							},
						})
						return nil
					}
				}
			}
		},
		HeartbeatInterval: 15 * time.Second,
	})

	return handler(c)
}
