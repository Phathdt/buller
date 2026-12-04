package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oaswrap/spec/adapter/fiberv3openapi"
	"github.com/oaswrap/spec/option"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/phathdt/buller/internal/models"
	"github.com/phathdt/buller/internal/runner"
)

// registerRunRoutes registers workflow run routes with OpenAPI documentation
func (s *Server) registerRunRoutes(api fiberv3openapi.Router) {
	api.Post("/runs", s.CreateRunHandler).With(
		option.Tags("runs"),
		option.OperationID("createRun"),
		option.Summary("Create a workflow run"),
		option.Description("Parse a multi-job workflow YAML, validate the DAG, and enqueue all jobs"),
		option.Request(new(models.CreateJobRequest), option.ContentRequired()),
		option.Response(fiber.StatusCreated, new(models.CreateRunResponse)),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Get("/runs/:id", s.GetRunHandler).With(
		option.Tags("runs"),
		option.OperationID("getRun"),
		option.Summary("Get workflow run by ID"),
		option.Description("Retrieve a workflow run and all its jobs with current status"),
		option.Response(fiber.StatusOK, new(models.WorkflowRunResponse)),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusNotFound, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Get("/runs/:id/logs", s.GetRunLogsHandler).With(
		option.Tags("runs"),
		option.OperationID("getRunLogs"),
		option.Summary("Get all logs for a workflow run"),
		option.Description("Retrieve all logs across all jobs in the run, flattened with job context"),
		option.Response(fiber.StatusOK, new(models.GetRunLogsResponse)),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusNotFound, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)
}

// CreateRunHandler handles POST /api/runs
func (s *Server) CreateRunHandler(c fiber.Ctx) error {
	var req models.CreateJobRequest

	if err := c.Bind().JSON(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request: " + err.Error()})
	}

	// Parse and validate the workflow YAML
	workflow, err := runner.ParseWorkflow(req.WorkflowYAML)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid workflow YAML: " + err.Error()})
	}

	// Validate DAG and extract ordered job specs
	specs, err := runner.ExtractOrderedJobSpecs(workflow)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	// Determine run name: prefer request Name, fall back to workflow name
	runName := req.Name
	if runName == "" {
		runName = workflow.Name
	}

	// Create the workflow run record
	wfRun, err := s.db.Queries.CreateWorkflowRun(c.Context(), sqlc.CreateWorkflowRunParams{
		Name:         runName,
		WorkflowYaml: req.WorkflowYAML,
	})
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to create workflow run")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create workflow run"})
	}

	runID := wfRun.ID

	// Apply request defaults
	maxAttempts := int32(req.MaxAttempts)
	if maxAttempts == 0 {
		maxAttempts = 3
	}
	timeoutSeconds := int32(req.TimeoutSeconds)
	if timeoutSeconds == 0 {
		timeoutSeconds = 21600 // 6 hours
	}
	labels := req.Labels
	if labels == nil {
		labels = []string{}
	}
	envVarsJSON, err := json.Marshal(req.EnvVars)
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to marshal env vars")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create workflow run"})
	}

	// Marshal secrets to JSON
	secretsJSON, err := json.Marshal(req.Secrets)
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to marshal secrets")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create workflow run"})
	}

	// Create one job row per spec
	jobInfos := make([]models.RunJobInfo, 0, len(specs))
	hasQueued := false

	for _, spec := range specs {
		jobName := fmt.Sprintf("%s/%s", workflow.Name, spec.JobID)
		jobNameCol := spec.JobID

		needs := spec.Needs // already []string{} when empty from ExtractOrderedJobSpecs

		// Jobs with no dependencies go straight to 'queued' so the notify
		// trigger fires and a runner picks them up. Jobs that have dependencies
		// are inserted with status='pending'; the trigger's WHEN clause
		// (NEW.status = 'queued') ensures they do NOT trigger a notification.
		if len(spec.Needs) == 0 {
			hasQueued = true
			createdJob, err := s.db.Queries.CreateJob(c.Context(), sqlc.CreateJobParams{
				Name:           jobName,
				WorkflowYaml:   req.WorkflowYAML,
				Labels:         labels,
				EnvVars:        envVarsJSON,
				Secrets:        secretsJSON,
				Priority:       int32(req.Priority),
				MaxAttempts:    maxAttempts,
				TimeoutSeconds: timeoutSeconds,
				WorkflowRunID:  &runID,
				JobName:        &jobNameCol,
				Needs:          needs,
			})
			if err != nil {
				s.logger.Error().Err(err).Str("job_name", jobName).Msg("Failed to create queued job for run")
				return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create job: " + jobName})
			}

			jobInfos = append(jobInfos, models.RunJobInfo{
				ID:      createdJob.ID,
				JobName: spec.JobID,
				Status:  "queued",
				Needs:   needs,
			})
		} else {
			// Insert directly with status='pending' so the notify trigger
			// does not fire (trigger WHEN NEW.status = 'queued').
			jobID, err := s.insertPendingJob(c, jobName, jobNameCol, req.WorkflowYAML,
				labels, envVarsJSON, secretsJSON, int32(req.Priority), maxAttempts, timeoutSeconds,
				runID, needs)
			if err != nil {
				s.logger.Error().Err(err).Str("job_name", jobName).Msg("Failed to create pending job for run")
				return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create job: " + jobName})
			}

			jobInfos = append(jobInfos, models.RunJobInfo{
				ID:      jobID,
				JobName: spec.JobID,
				Status:  "pending",
				Needs:   needs,
			})
		}
	}

	// Set run status: 'running' if at least one job is immediately queued
	runStatus := "pending"
	if hasQueued {
		runStatus = "running"
	}
	if err := s.db.Queries.UpdateWorkflowRunStatus(c.Context(), sqlc.UpdateWorkflowRunStatusParams{
		ID:     runID,
		Status: runStatus,
	}); err != nil {
		s.logger.Error().Err(err).Int64("run_id", runID).Msg("Failed to update workflow run status")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update run status"})
	}

	s.logger.Info().
		Int64("run_id", runID).
		Str("name", runName).
		Int("job_count", len(jobInfos)).
		Str("status", runStatus).
		Msg("Workflow run created")

	return c.Status(fiber.StatusCreated).JSON(models.CreateRunResponse{
		RunID:   runID,
		Jobs:    jobInfos,
		Message: "Workflow run created successfully",
	})
}

// insertPendingJob inserts a job row with status='pending' using the pool
// directly. The sqlc CreateJob query omits the status column so the DB default
// ('queued') would apply, which would fire the notify trigger. By inserting
// with an explicit status='pending' the trigger's WHEN clause
// (NEW.status = 'queued') ensures no spurious notification is sent.
func (s *Server) insertPendingJob(
	c fiber.Ctx,
	name, jobNameCol, workflowYAML string,
	labels []string,
	envVarsJSON []byte,
	secretsJSON []byte,
	priority, maxAttempts, timeoutSeconds int32,
	runID int64,
	needs []string,
) (int64, error) {
	const q = `
INSERT INTO jobs (
  name, workflow_yaml, labels, env_vars, secrets, priority, max_attempts,
  timeout_seconds, workflow_run_id, job_name, needs, status
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'pending'
)
RETURNING id`

	row := s.db.Pool.QueryRow(c.Context(), q,
		name,
		workflowYAML,
		labels,
		envVarsJSON,
		secretsJSON,
		priority,
		maxAttempts,
		timeoutSeconds,
		pgtype.Int8{Int64: runID, Valid: true},
		jobNameCol,
		needs,
	)

	var id int64
	if err := row.Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

// parseRunID parses and validates the :id route parameter
func parseRunID(c fiber.Ctx) (int64, error) {
	runIDStr := c.Params("id")
	runID, err := strconv.ParseInt(runIDStr, 10, 64)
	if err != nil || runID <= 0 {
		return 0, fmt.Errorf("invalid run ID: %s", runIDStr)
	}
	return runID, nil
}

// GetRunHandler handles GET /api/runs/:id
func (s *Server) GetRunHandler(c fiber.Ctx) error {
	runID, err := parseRunID(c)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	wfRun, err := s.db.Queries.GetWorkflowRun(c.Context(), runID)
	if err != nil {
		if err == sql.ErrNoRows {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Run not found"})
		}
		s.logger.Error().Err(err).Int64("run_id", runID).Msg("Failed to get workflow run")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to get run"})
	}

	sqlcJobs, err := s.db.Queries.ListJobsByRunID(c.Context(), &runID)
	if err != nil {
		s.logger.Error().Err(err).Int64("run_id", runID).Msg("Failed to list jobs for run")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to get run jobs"})
	}

	jobs := make([]models.RunJobInfo, 0, len(sqlcJobs))
	for _, j := range sqlcJobs {
		jobName := ""
		if j.JobName != nil {
			jobName = *j.JobName
		}
		needs := j.Needs
		if needs == nil {
			needs = []string{}
		}
		jobs = append(jobs, models.RunJobInfo{
			ID:      j.ID,
			JobName: jobName,
			Status:  j.Status,
			Needs:   needs,
		})
	}

	createdAt := ""
	if wfRun.CreatedAt.Valid {
		createdAt = wfRun.CreatedAt.Time.Format(time.RFC3339)
	}

	return c.JSON(models.WorkflowRunResponse{
		ID:        wfRun.ID,
		Name:      wfRun.Name,
		Status:    wfRun.Status,
		CreatedAt: createdAt,
		Jobs:      jobs,
	})
}

// GetRunLogsHandler handles GET /api/runs/:id/logs
func (s *Server) GetRunLogsHandler(c fiber.Ctx) error {
	runID, err := parseRunID(c)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	wfRun, err := s.db.Queries.GetWorkflowRun(c.Context(), runID)
	if err != nil {
		if err == sql.ErrNoRows {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Run not found"})
		}
		s.logger.Error().Err(err).Int64("run_id", runID).Msg("Failed to get workflow run")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to get run"})
	}

	sqlcJobs, err := s.db.Queries.ListJobsByRunID(c.Context(), &runID)
	if err != nil {
		s.logger.Error().Err(err).Int64("run_id", runID).Msg("Failed to list jobs for run")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to get run jobs"})
	}

	// Fetch logs for each job and flatten into a single array, ordered by job ID
	logs := make([]models.RunLogEntry, 0)
	for _, j := range sqlcJobs {
		jobName := ""
		if j.JobName != nil {
			jobName = *j.JobName
		}

		sqlcLogs, err := s.db.Queries.GetLogs(c.Context(), j.ID)
		if err != nil {
			s.logger.Error().Err(err).Int64("job_id", j.ID).Msg("Failed to get logs for job")
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to get run logs"})
		}

		for _, l := range sqlcLogs {
			ts := ""
			if l.Timestamp.Valid {
				ts = l.Timestamp.Time.Format(time.RFC3339)
			}
			logs = append(logs, models.RunLogEntry{
				JobID:     l.JobID,
				JobName:   jobName,
				Step:      l.Step,
				Seq:       int(l.Seq),
				Timestamp: ts,
				Line:      l.Line,
				Stream:    l.Stream,
			})
		}
	}

	_ = wfRun

	return c.JSON(models.GetRunLogsResponse{
		Logs: logs,
	})
}
