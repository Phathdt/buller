package api

import (
	"database/sql"
	"fmt"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
)

// StreamLogsHandler handles GET /jobs/:id/logs/stream (SSE)
func (s *Server) StreamLogsHandler(c *gin.Context) {
	jobIDStr := c.Param("id")
	jobID, err := strconv.ParseInt(jobIDStr, 10, 64)
	if err != nil {
		c.JSON(400, gin.H{"error": "Invalid job ID"})
		return
	}

	// Verify job exists
	job, err := s.db.Queries.GetJob(c.Request.Context(), jobID)
	if err != nil {
		if err == sql.ErrNoRows {
			c.JSON(404, gin.H{"error": "Job not found"})
			return
		}
		c.JSON(500, gin.H{"error": "Failed to get job"})
		return
	}

	// Set SSE headers
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")

	// Get initial logs
	sqlcLogs, err := s.db.Queries.GetLogs(c.Request.Context(), jobID)
	if err != nil {
		s.logger.Error().Err(err).Int64("job_id", jobID).Msg("Failed to get initial logs")
		return
	}

	// Send initial logs
	for _, sqlcLog := range sqlcLogs {
		log := database.ToInternalJobLog(sqlcLog)
		data := fmt.Sprintf("data: {\"job_id\":%d,\"step\":\"%s\",\"seq\":%d,\"timestamp\":\"%s\",\"line\":\"%s\",\"stream\":\"%s\"}\n\n",
			log.JobID, log.Step, log.Seq, log.Timestamp.Format(time.RFC3339), escapeJSON(log.Line), log.Stream)
		c.Writer.WriteString(data)
		c.Writer.Flush()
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
		case <-c.Request.Context().Done():
			return
		case <-ticker.C:
			// Check job status
			currentJob, err := s.db.Queries.GetJob(c.Request.Context(), jobID)
			if err != nil {
				return
			}

			// Get new logs since last timestamp
			newLogs, err := s.db.Queries.GetLatestLogs(c.Request.Context(), sqlc.GetLatestLogsParams{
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
				data := fmt.Sprintf("data: {\"job_id\":%d,\"step\":\"%s\",\"seq\":%d,\"timestamp\":\"%s\",\"line\":\"%s\",\"stream\":\"%s\"}\n\n",
					log.JobID, log.Step, log.Seq, log.Timestamp.Format(time.RFC3339), escapeJSON(log.Line), log.Stream)
				c.Writer.WriteString(data)
				c.Writer.Flush()

				logTime := sqlcLog.Timestamp.Time
				if logTime.After(lastTimestamp) {
					lastTimestamp = logTime
				}
			}

			// If job is completed, close stream
			if currentJob.Status == "success" || currentJob.Status == "failure" {
				// Send completion event
				c.Writer.WriteString(fmt.Sprintf("data: {\"type\":\"complete\",\"status\":\"%s\"}\n\n", job.Status))
				c.Writer.Flush()
				return
			}
		}
	}
}

// escapeJSON escapes special characters in JSON strings
func escapeJSON(s string) string {
	// Simple escape for quotes and backslashes
	result := ""
	for _, r := range s {
		switch r {
		case '"':
			result += "\\\""
		case '\\':
			result += "\\\\"
		case '\n':
			result += "\\n"
		case '\r':
			result += "\\r"
		case '\t':
			result += "\\t"
		default:
			result += string(r)
		}
	}
	return result
}
