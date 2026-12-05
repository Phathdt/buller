package api

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/oaswrap/spec/adapter/fiberv3openapi"
	"github.com/oaswrap/spec/option"
	"github.com/phathdt/buller/internal/models"
	"github.com/phathdt/buller/internal/runner/agent"
)

// registerAgentRoutes registers agent interaction routes with OpenAPI documentation
func (s *Server) registerAgentRoutes(api fiberv3openapi.Router) {
	api.Post("/jobs/:id/messages", s.SendAgentMessageHandler).With(
		option.Tags("agent"),
		option.OperationID("sendAgentMessage"),
		option.Summary("Send a message to an interactive agent job"),
		option.Description("Send a message to a Claude agent running in interactive mode (planning phase)"),
		option.Request(new(models.SendMessageRequest), option.ContentRequired()),
		option.Response(fiber.StatusOK, new(models.SendMessageResponse)),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusNotFound, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)
}

// SendAgentMessageHandler handles POST /api/jobs/:id/messages
func (s *Server) SendAgentMessageHandler(c fiber.Ctx) error {
	jobID, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid job ID",
		})
	}

	var req models.SendMessageRequest
	if err := c.Bind().JSON(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid request body",
		})
	}

	if req.Message == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Message is required",
		})
	}

	// Get the job to find its container info
	job, err := s.db.Queries.GetJob(c.Context(), jobID)
	if err != nil {
		s.logger.Error().Err(err).Int64("job_id", jobID).Msg("job not found")
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "Job not found",
		})
	}

	// Check if job is in running status
	if job.Status != "running" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fmt.Sprintf("Job is not running (status: %s)", job.Status),
		})
	}

	// Check if container info is available
	if job.ContainerHost == nil || job.ContainerPort == nil {
		s.logger.Warn().
			Int64("job_id", jobID).
			Msg("container info not available, job may not be an agent job")
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Agent container info not available. This job may not be an interactive agent job.",
		})
	}

	// Build agent service URL
	agentBaseURL := fmt.Sprintf("http://%s:%d", *job.ContainerHost, *job.ContainerPort)

	s.logger.Info().
		Int64("job_id", jobID).
		Str("agent_url", agentBaseURL).
		Str("message", req.Message).
		Msg("forwarding message to agent container")

	// Create agent client
	agentClient := agent.NewAgentClient(agentBaseURL, 60*time.Second, s.logger)

	// Forward message to agent container
	ctx, cancel := context.WithTimeout(c.Context(), 60*time.Second)
	defer cancel()

	resp, err := agentClient.SendMessage(ctx, req.Message)
	if err != nil {
		s.logger.Error().
			Err(err).
			Int64("job_id", jobID).
			Str("agent_url", agentBaseURL).
			Msg("failed to forward message to agent")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": fmt.Sprintf("Failed to communicate with agent: %v", err),
		})
	}

	// Update last activity timestamp
	if err := s.db.Queries.UpdateJobActivity(c.Context(), jobID); err != nil {
		s.logger.Warn().Err(err).Int64("job_id", jobID).Msg("failed to update job activity")
	}

	s.logger.Info().
		Int64("job_id", jobID).
		Str("session_id", resp.SessionID).
		Str("stop_reason", resp.StopReason).
		Msg("agent message forwarded successfully")

	// Return agent response
	return c.JSON(models.SendMessageResponse{
		Response:  resp.Response,
		SessionID: resp.SessionID,
	})
}
