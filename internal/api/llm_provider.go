package api

import (
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/oaswrap/spec/adapter/fiberv3openapi"
	"github.com/oaswrap/spec/option"
	"github.com/phathdt/buller/internal/models"
)

// registerLLMProviderRoutes registers LLM provider management endpoints.
// Routes follow the repo's existing /api/... convention (no /v1 prefix).
func (s *Server) registerLLMProviderRoutes(api fiberv3openapi.Router) {
	api.Get("/llm/providers", s.ListLLMProvidersHandler).With(
		option.Tags("llm-providers"),
		option.OperationID("listLLMProviders"),
		option.Summary("List all LLM providers"),
		option.Response(fiber.StatusOK, new(models.ListLLMProvidersResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Post("/llm/providers", s.CreateLLMProviderHandler).With(
		option.Tags("llm-providers"),
		option.OperationID("createLLMProvider"),
		option.Summary("Create an LLM provider"),
		option.Request(new(models.CreateLLMProviderRequest), option.ContentRequired()),
		option.Response(fiber.StatusCreated, new(models.LLMProvider)),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Put("/llm/providers/:id", s.UpdateLLMProviderHandler).With(
		option.Tags("llm-providers"),
		option.OperationID("updateLLMProvider"),
		option.Summary("Update an LLM provider"),
		option.Request(new(models.CreateLLMProviderRequest), option.ContentRequired()),
		option.Response(fiber.StatusOK, new(models.LLMProvider)),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusNotFound, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Delete("/llm/providers/:id", s.DeleteLLMProviderHandler).With(
		option.Tags("llm-providers"),
		option.OperationID("deleteLLMProvider"),
		option.Summary("Delete an LLM provider"),
		option.Response(fiber.StatusNoContent, "Deleted"),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusNotFound, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)
}

// registerLLMBindingRoutes registers project-level LLM binding endpoints.
func (s *Server) registerLLMBindingRoutes(api fiberv3openapi.Router) {
	api.Get("/projects/:id/llm-bindings", s.ListLLMBindingsHandler).With(
		option.Tags("llm-providers"),
		option.OperationID("listLLMBindings"),
		option.Summary("List LLM bindings for a project"),
		option.Response(fiber.StatusOK, new(models.ListLLMBindingsResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Post("/projects/:id/llm-bindings", s.CreateLLMBindingHandler).With(
		option.Tags("llm-providers"),
		option.OperationID("createLLMBinding"),
		option.Summary("Bind an LLM provider to a project"),
		option.Request(new(models.CreateLLMBindingRequest), option.ContentRequired()),
		option.Response(fiber.StatusCreated, new(models.LLMBinding)),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Delete("/projects/:id/llm-bindings/:binding_id", s.DeleteLLMBindingHandler).With(
		option.Tags("llm-providers"),
		option.OperationID("deleteLLMBinding"),
		option.Summary("Remove an LLM binding from a project"),
		option.Response(fiber.StatusNoContent, "Deleted"),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusNotFound, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)
}

// ListLLMProvidersHandler handles GET /api/llm/providers
func (s *Server) ListLLMProvidersHandler(c fiber.Ctx) error {
	rows, err := s.db.Pool.Query(c.Context(), `
		SELECT id, org_id, alias, base_url, enabled, created_at
		FROM llm_providers
		ORDER BY created_at ASC`)
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to list llm providers")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to list providers"})
	}
	defer rows.Close()

	providers := make([]models.LLMProvider, 0)
	for rows.Next() {
		var p models.LLMProvider
		if err := rows.Scan(&p.ID, &p.OrgID, &p.Alias, &p.BaseURL, &p.Enabled, &p.CreatedAt); err != nil {
			s.logger.Error().Err(err).Msg("Failed to scan llm provider")
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to list providers"})
		}
		providers = append(providers, p)
	}

	return c.JSON(models.ListLLMProvidersResponse{Providers: providers})
}

// CreateLLMProviderHandler handles POST /api/llm/providers
func (s *Server) CreateLLMProviderHandler(c fiber.Ctx) error {
	var req models.CreateLLMProviderRequest
	if err := c.Bind().JSON(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request: " + err.Error()})
	}
	if req.Alias == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Alias is required"})
	}

	orgID := req.OrgID
	if orgID == "" {
		orgID = "default"
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	p := models.LLMProvider{
		OrgID:   orgID,
		Alias:   req.Alias,
		BaseURL: req.BaseURL,
		Enabled: enabled,
	}

	err := s.db.Pool.QueryRow(c.Context(), `
		INSERT INTO llm_providers (org_id, alias, base_url, enabled)
		VALUES ($1, $2, $3, $4)
		RETURNING id, created_at`,
		p.OrgID, p.Alias, p.BaseURL, p.Enabled,
	).Scan(&p.ID, &p.CreatedAt)
	if err != nil {
		s.logger.Error().Err(err).Str("alias", p.Alias).Msg("Failed to create llm provider")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create provider"})
	}

	s.logger.Info().Str("provider_id", p.ID).Str("alias", p.Alias).Msg("LLM provider created")
	return c.Status(fiber.StatusCreated).JSON(p)
}

// UpdateLLMProviderHandler handles PUT /api/llm/providers/:id
func (s *Server) UpdateLLMProviderHandler(c fiber.Ctx) error {
	id := c.Params("id")
	if _, err := uuid.Parse(id); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid provider ID"})
	}

	var req models.CreateLLMProviderRequest
	if err := c.Bind().JSON(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request: " + err.Error()})
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	baseURL := req.BaseURL

	p := models.LLMProvider{ID: id, BaseURL: baseURL, Enabled: enabled}
	err := s.db.Pool.QueryRow(c.Context(), `
		UPDATE llm_providers
		SET base_url = COALESCE(NULLIF($2, ''), base_url), enabled = $3
		WHERE id = $1
		RETURNING org_id, alias, base_url, enabled, created_at`,
		id, baseURL, enabled,
	).Scan(&p.OrgID, &p.Alias, &p.BaseURL, &p.Enabled, &p.CreatedAt)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Provider not found"})
		}
		s.logger.Error().Err(err).Str("provider_id", id).Msg("Failed to update llm provider")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update provider"})
	}

	s.logger.Info().Str("provider_id", id).Str("alias", p.Alias).Msg("LLM provider updated")
	return c.JSON(p)
}

// DeleteLLMProviderHandler handles DELETE /api/llm/providers/:id
func (s *Server) DeleteLLMProviderHandler(c fiber.Ctx) error {
	id := c.Params("id")
	if _, err := uuid.Parse(id); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid provider ID"})
	}

	tag, err := s.db.Pool.Exec(c.Context(), `DELETE FROM llm_providers WHERE id = $1`, id)
	if err != nil {
		s.logger.Error().Err(err).Str("provider_id", id).Msg("Failed to delete llm provider")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete provider"})
	}
	if tag.RowsAffected() == 0 {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Provider not found"})
	}

	s.logger.Info().Str("provider_id", id).Msg("LLM provider deleted")
	return c.SendStatus(fiber.StatusNoContent)
}

// ListLLMBindingsHandler handles GET /api/projects/:id/llm-bindings
func (s *Server) ListLLMBindingsHandler(c fiber.Ctx) error {
	projectID := c.Params("id")

	rows, err := s.db.Pool.Query(c.Context(), `
		SELECT id, project_id, provider_id, permission, created_at
		FROM project_llm_bindings
		WHERE project_id = $1
		ORDER BY created_at ASC`, projectID)
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to list llm bindings")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to list bindings"})
	}
	defer rows.Close()

	bindings := make([]models.LLMBinding, 0)
	for rows.Next() {
		var b models.LLMBinding
		if err := rows.Scan(&b.ID, &b.ProjectID, &b.ProviderID, &b.Permission, &b.CreatedAt); err != nil {
			s.logger.Error().Err(err).Msg("Failed to scan llm binding")
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to list bindings"})
		}
		bindings = append(bindings, b)
	}

	return c.JSON(models.ListLLMBindingsResponse{Bindings: bindings})
}

// CreateLLMBindingHandler handles POST /api/projects/:id/llm-bindings
func (s *Server) CreateLLMBindingHandler(c fiber.Ctx) error {
	projectID := c.Params("id")

	var req models.CreateLLMBindingRequest
	if err := c.Bind().JSON(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request: " + err.Error()})
	}
	if _, err := uuid.Parse(req.ProviderID); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid provider ID"})
	}

	permission := req.Permission
	if permission == "" {
		permission = "read"
	}
	if permission != "read" && permission != "write" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Permission must be read or write"})
	}

	b := models.LLMBinding{
		ProjectID:  projectID,
		ProviderID: req.ProviderID,
		Permission: permission,
	}
	err := s.db.Pool.QueryRow(c.Context(), `
		INSERT INTO project_llm_bindings (project_id, provider_id, permission)
		VALUES ($1, $2, $3)
		RETURNING id, created_at`,
		projectID, req.ProviderID, permission,
	).Scan(&b.ID, &b.CreatedAt)
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to create llm binding")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create binding"})
	}

	s.logger.Info().Str("binding_id", b.ID).Str("project_id", projectID).Msg("LLM binding created")
	return c.Status(fiber.StatusCreated).JSON(b)
}

// DeleteLLMBindingHandler handles DELETE /api/projects/:id/llm-bindings/:binding_id
func (s *Server) DeleteLLMBindingHandler(c fiber.Ctx) error {
	bindingID := c.Params("binding_id")
	if _, err := uuid.Parse(bindingID); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid binding ID"})
	}

	tag, err := s.db.Pool.Exec(c.Context(), `DELETE FROM project_llm_bindings WHERE id = $1`, bindingID)
	if err != nil {
		s.logger.Error().Err(err).Str("binding_id", bindingID).Msg("Failed to delete llm binding")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete binding"})
	}
	if tag.RowsAffected() == 0 {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Binding not found"})
	}

	s.logger.Info().Str("binding_id", bindingID).Msg("LLM binding deleted")
	return c.SendStatus(fiber.StatusNoContent)
}
