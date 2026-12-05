package api

import (
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/oaswrap/spec/adapter/fiberv3openapi"
	"github.com/oaswrap/spec/option"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/phathdt/buller/internal/models"
)

// registerApprovalRoutes registers job approval routes with OpenAPI documentation
func (s *Server) registerApprovalRoutes(api fiberv3openapi.Router) {
	api.Post("/jobs/:id/approve", s.ApproveJobHandler).With(
		option.Tags("approvals"),
		option.OperationID("approveJob"),
		option.Summary("Approve a job waiting for approval"),
		option.Description("Approve a job that is in waiting_approval status and resume execution"),
		option.Response(fiber.StatusOK, new(models.ApproveJobResponse)),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusNotFound, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Post("/jobs/:id/reject", s.RejectJobHandler).With(
		option.Tags("approvals"),
		option.OperationID("rejectJob"),
		option.Summary("Reject a job waiting for approval"),
		option.Description("Reject a job that is in waiting_approval status and mark it as failed"),
		option.Request(new(models.RejectJobRequest), option.ContentRequired()),
		option.Response(fiber.StatusOK, new(models.RejectJobResponse)),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusNotFound, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Get("/jobs/waiting-approval", s.GetJobsWaitingApprovalHandler).With(
		option.Tags("approvals"),
		option.OperationID("getJobsWaitingApproval"),
		option.Summary("List jobs waiting for approval"),
		option.Description("Get a list of jobs that are currently waiting for approval"),
		option.Response(fiber.StatusOK, new(models.ListJobsWaitingApprovalResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)
}

// ApproveJobHandler handles POST /api/jobs/:id/approve
func (s *Server) ApproveJobHandler(c fiber.Ctx) error {
	jobID, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid job ID",
		})
	}

	// Get user ID from auth middleware (for now, use a default value)
	// In production, this would come from: c.Locals("user_id").(string)
	userID := "system"

	// Approve the job
	if err := s.db.Queries.ApproveJob(c.Context(), sqlc.ApproveJobParams{
		ID:         jobID,
		ApprovedBy: &userID,
	}); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Job not waiting for approval or not found",
		})
	}

	// Notify PostgreSQL channel for worker to pick up
	if _, err := s.db.Pool.Exec(c.Context(), "NOTIFY job_approval_channel, $1", jobID); err != nil {
		s.logger.Warn().Err(err).Int64("job_id", jobID).Msg("failed to notify approval channel")
	}

	s.logger.Info().Int64("job_id", jobID).Str("approved_by", userID).Msg("job approved")

	return c.JSON(fiber.Map{
		"status":  "approved",
		"job_id":  jobID,
		"message": "Job approved and will resume execution",
	})
}

// RejectJobHandler handles POST /api/jobs/:id/reject
func (s *Server) RejectJobHandler(c fiber.Ctx) error {
	jobID, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid job ID",
		})
	}

	var req struct {
		Reason string `json:"reason"`
	}

	if err := c.Bind().JSON(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid request body",
		})
	}

	if req.Reason == "" {
		req.Reason = "Job rejected by user"
	}

	// Reject the job
	if err := s.db.Queries.RejectJob(c.Context(), sqlc.RejectJobParams{
		ID:        jobID,
		LastError: &req.Reason,
	}); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Job not waiting for approval or not found",
		})
	}

	// Notify PostgreSQL channel for worker to pick up
	if _, err := s.db.Pool.Exec(c.Context(), "NOTIFY job_approval_channel, $1", jobID); err != nil {
		s.logger.Warn().Err(err).Int64("job_id", jobID).Msg("failed to notify rejection channel")
	}

	s.logger.Info().Int64("job_id", jobID).Str("reason", req.Reason).Msg("job rejected")

	return c.JSON(fiber.Map{
		"status":  "rejected",
		"job_id":  jobID,
		"message": "Job rejected and marked as failed",
	})
}

// GetJobsWaitingApprovalHandler handles GET /api/jobs/waiting-approval
func (s *Server) GetJobsWaitingApprovalHandler(c fiber.Ctx) error {
	limitStr := c.Query("limit", "50")
	limit, err := strconv.Atoi(limitStr)
	if err != nil || limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}

	jobs, err := s.db.Queries.GetJobsWaitingApproval(c.Context(), int32(limit))
	if err != nil {
		s.logger.Error().Err(err).Msg("failed to get jobs waiting approval")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to retrieve jobs",
		})
	}

	// Convert to response format (strip secrets)
	jobResponses := make([]JobResponse, len(jobs))
	for i, sqlcJob := range jobs {
		job, err := database.ToInternalJob(sqlcJob)
		if err != nil {
			s.logger.Warn().Err(err).Int64("job_id", sqlcJob.ID).Msg("failed to convert job")
			continue
		}
		jobResponses[i] = toJobResponse(job)
	}

	return c.JSON(fiber.Map{
		"jobs":  jobResponses,
		"count": len(jobResponses),
	})
}
