package api

import (
	"database/sql"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/phathdt/buller/internal/models"
	"gopkg.in/yaml.v3"
)

// CreateJobHandler handles POST /jobs
func (s *Server) CreateJobHandler(c *gin.Context) {
	var req models.CreateJobRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request: " + err.Error()})
		return
	}

	// Validate workflow YAML
	var workflow models.Workflow
	if err := yaml.Unmarshal([]byte(req.WorkflowYAML), &workflow); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid workflow YAML: " + err.Error()})
		return
	}

	// Validate workflow structure
	if workflow.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Workflow name is required"})
		return
	}

	if len(workflow.Jobs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Workflow must have at least one job"})
		return
	}

	// Convert to sqlc params
	params, err := database.ToSqlcCreateJobParams(req)
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to convert job params")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create job"})
		return
	}

	// Create job in database using sqlc
	job, err := s.db.Queries.CreateJob(c.Request.Context(), params)
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to create job")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create job"})
		return
	}

	s.logger.Info().Int64("job_id", job.ID).Str("name", req.Name).Msg("Job created")

	c.JSON(http.StatusCreated, gin.H{
		"id":      job.ID,
		"message": "Job created successfully",
	})
}

// GetJobHandler handles GET /jobs/:id
func (s *Server) GetJobHandler(c *gin.Context) {
	jobIDStr := c.Param("id")
	jobID, err := strconv.ParseInt(jobIDStr, 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid job ID"})
		return
	}

	sqlcJob, err := s.db.Queries.GetJob(c.Request.Context(), jobID)
	if err != nil {
		if err == sql.ErrNoRows {
			c.JSON(http.StatusNotFound, gin.H{"error": "Job not found"})
			return
		}
		s.logger.Error().Err(err).Int64("job_id", jobID).Msg("Failed to get job")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get job"})
		return
	}

	// Convert to internal model
	job, err := database.ToInternalJob(sqlcJob)
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to convert job")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get job"})
		return
	}

	c.JSON(http.StatusOK, job)
}

// ListJobsHandler handles GET /jobs
func (s *Server) ListJobsHandler(c *gin.Context) {
	status := c.Query("status")
	limitStr := c.DefaultQuery("limit", "10")
	offsetStr := c.DefaultQuery("offset", "0")

	limit, err := strconv.ParseInt(limitStr, 10, 32)
	if err != nil || limit <= 0 {
		limit = 10
	}

	offset, err := strconv.ParseInt(offsetStr, 10, 32)
	if err != nil || offset < 0 {
		offset = 0
	}

	// Prepare status filter (nullable)
	var statusFilter *string
	if status != "" {
		statusFilter = &status
	}

	// Get jobs from database
	sqlcJobs, err := s.db.Queries.ListJobs(c.Request.Context(), sqlc.ListJobsParams{
		Status: statusFilter,
		Limit:  int32(limit),
		Offset: int32(offset),
	})
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to list jobs")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list jobs"})
		return
	}

	// Get total count
	count, err := s.db.Queries.CountJobs(c.Request.Context(), statusFilter)
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to count jobs")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count jobs"})
		return
	}

	// Convert to internal models
	jobs := make([]*models.Job, 0, len(sqlcJobs))
	for _, sqlcJob := range sqlcJobs {
		job, err := database.ToInternalJob(sqlcJob)
		if err != nil {
			s.logger.Error().Err(err).Msg("Failed to convert job")
			continue
		}
		jobs = append(jobs, job)
	}

	c.JSON(http.StatusOK, gin.H{
		"jobs":  jobs,
		"total": count,
	})
}

// GetLogsHandler handles GET /jobs/:id/logs
func (s *Server) GetLogsHandler(c *gin.Context) {
	jobIDStr := c.Param("id")
	jobID, err := strconv.ParseInt(jobIDStr, 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid job ID"})
		return
	}

	sqlcLogs, err := s.db.Queries.GetLogs(c.Request.Context(), jobID)
	if err != nil {
		s.logger.Error().Err(err).Int64("job_id", jobID).Msg("Failed to get logs")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get logs"})
		return
	}

	// Convert to internal models
	logs := make([]models.JobLog, len(sqlcLogs))
	for i, sqlcLog := range sqlcLogs {
		logs[i] = database.ToInternalJobLog(sqlcLog)
	}

	c.JSON(http.StatusOK, gin.H{
		"logs": logs,
	})
}
