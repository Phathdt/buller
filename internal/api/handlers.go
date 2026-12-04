package api

import (
	"database/sql"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/oaswrap/spec/adapter/fiberv3openapi"
	"github.com/oaswrap/spec/option"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/phathdt/buller/internal/models"
	"gopkg.in/yaml.v3"
)

// JobResponse is the API response for job objects (secrets stripped for security)
type JobResponse struct {
	ID             int64             `json:"id"`
	Name           string            `json:"name"`
	WorkflowYAML   string            `json:"workflow_yaml"`
	Labels         []string          `json:"labels"`
	EnvVars        map[string]string `json:"env_vars"`
	// Secrets intentionally omitted
	Status         models.JobStatus `json:"status"`
	Attempt        int              `json:"attempt"`
	MaxAttempts    int              `json:"max_attempts"`
	Priority       int              `json:"priority"`
	ScheduledAt    time.Time        `json:"scheduled_at"`
	TimeoutSeconds int              `json:"timeout_seconds"`
	CreatedAt      time.Time        `json:"created_at"`
	LastError      *string          `json:"last_error,omitempty"`
	LeaseUntil     *time.Time       `json:"lease_until,omitempty"`
	RunnerID       *string          `json:"runner_id,omitempty"`
	StartedAt      *time.Time       `json:"started_at,omitempty"`
	CompletedAt    *time.Time       `json:"completed_at,omitempty"`
	WorkflowRunID  *int64           `json:"workflow_run_id,omitempty"`
	JobName        *string          `json:"job_name,omitempty"`
	Needs          []string         `json:"needs,omitempty"`
}

// toJobResponse converts internal Job to API response (strips secrets)
func toJobResponse(job *models.Job) JobResponse {
	return JobResponse{
		ID:             job.ID,
		Name:           job.Name,
		WorkflowYAML:   job.WorkflowYAML,
		Labels:         job.Labels,
		EnvVars:        job.EnvVars,
		Status:         job.Status,
		Attempt:        job.Attempt,
		MaxAttempts:    job.MaxAttempts,
		Priority:       job.Priority,
		ScheduledAt:    job.ScheduledAt,
		TimeoutSeconds: job.TimeoutSeconds,
		CreatedAt:      job.CreatedAt,
		LastError:      job.LastError,
		LeaseUntil:     job.LeaseUntil,
		RunnerID:       job.RunnerID,
		StartedAt:      job.StartedAt,
		CompletedAt:    job.CompletedAt,
		WorkflowRunID:  job.WorkflowRunID,
		JobName:        job.JobName,
		Needs:          job.Needs,
	}
}

// registerJobRoutes registers job-related routes with OpenAPI documentation
func (s *Server) registerJobRoutes(api fiberv3openapi.Router) {
	api.Post("/jobs", s.CreateJobHandler).With(
		option.Tags("jobs"),
		option.OperationID("createJob"),
		option.Summary("Create a new job"),
		option.Description("Enqueue a job with workflow YAML for execution"),
		option.Request(new(models.CreateJobRequest), option.ContentRequired()),
		option.Response(fiber.StatusCreated, new(models.CreateJobResponse)),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Get("/jobs", s.ListJobsHandler).With(
		option.Tags("jobs"),
		option.OperationID("listJobs"),
		option.Summary("List all jobs"),
		option.Description("Get a paginated list of jobs with optional status filter"),
		option.Response(fiber.StatusOK, new(models.ListJobsResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Get("/jobs/:id", s.GetJobHandler).With(
		option.Tags("jobs"),
		option.OperationID("getJob"),
		option.Summary("Get job by ID"),
		option.Description("Retrieve detailed information about a specific job"),
		option.Response(fiber.StatusOK, new(models.Job)),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusNotFound, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)
}

// registerLogRoutes registers log-related routes with OpenAPI documentation
func (s *Server) registerLogRoutes(api fiberv3openapi.Router) {
	api.Get("/jobs/:id/logs", s.GetLogsHandler).With(
		option.Tags("logs"),
		option.OperationID("getJobLogs"),
		option.Summary("Get job logs"),
		option.Description("Retrieve all logs for a specific job"),
		option.Response(fiber.StatusOK, new(models.GetLogsResponse)),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Get("/jobs/:id/logs/stream", s.StreamLogsHandler).With(
		option.Tags("logs"),
		option.OperationID("streamJobLogs"),
		option.Summary("Stream job logs (SSE)"),
		option.Description("Server-Sent Events endpoint for real-time log streaming"),
		option.Response(fiber.StatusOK, "SSE stream"),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusNotFound, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)
}

// registerRunnerRoutes registers runner-related routes with OpenAPI documentation
func (s *Server) registerRunnerRoutes(api fiberv3openapi.Router) {
	api.Get("/runners", s.ListRunnersHandler).With(
		option.Tags("runners"),
		option.OperationID("listRunners"),
		option.Summary("List active runners"),
		option.Description("Get a list of currently active runners with their stats"),
		option.Response(fiber.StatusOK, new(models.ListRunnersResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)
}

// CreateJobHandler handles POST /api/jobs
func (s *Server) CreateJobHandler(c fiber.Ctx) error {
	var req models.CreateJobRequest

	if err := c.Bind().JSON(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request: " + err.Error()})
	}

	// Validate workflow YAML
	var workflow models.Workflow
	if err := yaml.Unmarshal([]byte(req.WorkflowYAML), &workflow); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid workflow YAML: " + err.Error()})
	}

	// Validate workflow structure
	if workflow.Name == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Workflow name is required"})
	}

	if len(workflow.Jobs) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Workflow must have at least one job"})
	}

	// Convert to sqlc params
	params, err := database.ToSqlcCreateJobParams(req)
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to convert job params")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create job"})
	}

	// Create job in database using sqlc
	job, err := s.db.Queries.CreateJob(c.Context(), params)
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to create job")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create job"})
	}

	s.logger.Info().Int64("job_id", job.ID).Str("name", req.Name).Msg("Job created")

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"id":      job.ID,
		"message": "Job created successfully",
	})
}

// GetJobHandler handles GET /api/jobs/:id
func (s *Server) GetJobHandler(c fiber.Ctx) error {
	jobIDStr := c.Params("id")
	jobID, err := strconv.ParseInt(jobIDStr, 10, 64)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid job ID"})
	}

	sqlcJob, err := s.db.Queries.GetJob(c.Context(), jobID)
	if err != nil {
		if err == sql.ErrNoRows {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Job not found"})
		}
		s.logger.Error().Err(err).Int64("job_id", jobID).Msg("Failed to get job")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to get job"})
	}

	// Convert to internal model
	job, err := database.ToInternalJob(sqlcJob)
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to convert job")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to get job"})
	}

	// Strip secrets from response
	return c.JSON(toJobResponse(job))
}

// ListJobsHandler handles GET /api/jobs
func (s *Server) ListJobsHandler(c fiber.Ctx) error {
	status := c.Query("status")
	limitStr := c.Query("limit", "10")
	offsetStr := c.Query("offset", "0")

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
	sqlcJobs, err := s.db.Queries.ListJobs(c.Context(), sqlc.ListJobsParams{
		Status: statusFilter,
		Limit:  int32(limit),
		Offset: int32(offset),
	})
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to list jobs")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to list jobs"})
	}

	// Get total count
	count, err := s.db.Queries.CountJobs(c.Context(), statusFilter)
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to count jobs")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to count jobs"})
	}

	// Convert to internal models
	jobs := make([]JobResponse, 0, len(sqlcJobs))
	for _, sqlcJob := range sqlcJobs {
		job, err := database.ToInternalJob(sqlcJob)
		if err != nil {
			s.logger.Error().Err(err).Msg("Failed to convert job")
			continue
		}
		jobs = append(jobs, toJobResponse(job))
	}

	return c.JSON(fiber.Map{
		"jobs":  jobs,
		"total": count,
	})
}

// GetLogsHandler handles GET /api/jobs/:id/logs
func (s *Server) GetLogsHandler(c fiber.Ctx) error {
	jobIDStr := c.Params("id")
	jobID, err := strconv.ParseInt(jobIDStr, 10, 64)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid job ID"})
	}

	sqlcLogs, err := s.db.Queries.GetLogs(c.Context(), jobID)
	if err != nil {
		s.logger.Error().Err(err).Int64("job_id", jobID).Msg("Failed to get logs")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to get logs"})
	}

	// Convert to internal models
	logs := make([]models.JobLog, len(sqlcLogs))
	for i, sqlcLog := range sqlcLogs {
		logs[i] = database.ToInternalJobLog(sqlcLog)
	}

	return c.JSON(fiber.Map{
		"logs": logs,
	})
}

// ListRunnersHandler handles GET /api/runners
func (s *Server) ListRunnersHandler(c fiber.Ctx) error {
	sqlcRunners, err := s.db.Queries.GetActiveRunners(c.Context())
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to get runners")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to get runners"})
	}

	// Convert to response format with status
	runners := make([]*models.Runner, 0, len(sqlcRunners))
	now := time.Now()
	for _, sqlcRunner := range sqlcRunners {
		status := string(models.RunnerStatusOnline)
		lastHeartbeat := sqlcRunner.LastHeartbeat.Time
		if now.Sub(lastHeartbeat) > 30*time.Second {
			status = string(models.RunnerStatusOffline)
		}

		runners = append(runners, &models.Runner{
			ID:            sqlcRunner.ID,
			Hostname:      sqlcRunner.Hostname,
			StartedAt:     sqlcRunner.StartedAt.Time,
			LastHeartbeat: lastHeartbeat,
			JobsCompleted: sqlcRunner.JobsCompleted,
			JobsFailed:    sqlcRunner.JobsFailed,
			Status:        status,
		})
	}

	return c.JSON(fiber.Map{
		"runners": runners,
		"total":   len(runners),
	})
}
