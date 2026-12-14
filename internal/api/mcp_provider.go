package api

import (
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/oaswrap/spec/adapter/fiberv3openapi"
	"github.com/oaswrap/spec/option"
	"github.com/phathdt/buller/internal/models"
)

// registerMCPProviderRoutes registers MCP provider management endpoints.
func (s *Server) registerMCPProviderRoutes(api fiberv3openapi.Router) {
	api.Get("/mcp/providers", s.ListMCPProvidersHandler).With(
		option.Tags("mcp-providers"),
		option.OperationID("listMCPProviders"),
		option.Summary("List all MCP providers"),
		option.Response(fiber.StatusOK, new(models.ListMCPProvidersResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Post("/mcp/providers", s.CreateMCPProviderHandler).With(
		option.Tags("mcp-providers"),
		option.OperationID("createMCPProvider"),
		option.Summary("Create an MCP provider"),
		option.Request(new(models.CreateMCPProviderRequest), option.ContentRequired()),
		option.Response(fiber.StatusCreated, new(models.MCPProvider)),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Put("/mcp/providers/:id", s.UpdateMCPProviderHandler).With(
		option.Tags("mcp-providers"),
		option.OperationID("updateMCPProvider"),
		option.Summary("Update an MCP provider"),
		option.Request(new(models.CreateMCPProviderRequest), option.ContentRequired()),
		option.Response(fiber.StatusOK, new(models.MCPProvider)),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusNotFound, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Delete("/mcp/providers/:id", s.DeleteMCPProviderHandler).With(
		option.Tags("mcp-providers"),
		option.OperationID("deleteMCPProvider"),
		option.Summary("Delete an MCP provider"),
		option.Response(fiber.StatusNoContent, "Deleted"),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusNotFound, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)
}

// registerMCPBindingRoutes registers project-level MCP binding endpoints.
func (s *Server) registerMCPBindingRoutes(api fiberv3openapi.Router) {
	api.Get("/projects/:id/mcp-bindings", s.ListMCPBindingsHandler).With(
		option.Tags("mcp-providers"),
		option.OperationID("listMCPBindings"),
		option.Summary("List MCP bindings for a project"),
		option.Response(fiber.StatusOK, new(models.ListMCPBindingsResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Post("/projects/:id/mcp-bindings", s.CreateMCPBindingHandler).With(
		option.Tags("mcp-providers"),
		option.OperationID("createMCPBinding"),
		option.Summary("Bind an MCP provider to a project"),
		option.Request(new(models.CreateMCPBindingRequest), option.ContentRequired()),
		option.Response(fiber.StatusCreated, new(models.MCPBinding)),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Delete("/projects/:id/mcp-bindings/:binding_id", s.DeleteMCPBindingHandler).With(
		option.Tags("mcp-providers"),
		option.OperationID("deleteMCPBinding"),
		option.Summary("Remove an MCP binding from a project"),
		option.Response(fiber.StatusNoContent, "Deleted"),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusNotFound, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)
}

// ListMCPProvidersHandler handles GET /api/mcp/providers
func (s *Server) ListMCPProvidersHandler(c fiber.Ctx) error {
	rows, err := s.db.Pool.Query(c.Context(), `
		SELECT id, org_id, alias, mcp_url, enabled, created_at
		FROM mcp_providers
		ORDER BY created_at ASC`)
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to list mcp providers")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to list providers"})
	}
	defer rows.Close()

	providers := make([]models.MCPProvider, 0)
	for rows.Next() {
		var p models.MCPProvider
		if err := rows.Scan(&p.ID, &p.OrgID, &p.Alias, &p.MCPURL, &p.Enabled, &p.CreatedAt); err != nil {
			s.logger.Error().Err(err).Msg("Failed to scan mcp provider")
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to list providers"})
		}
		providers = append(providers, p)
	}

	return c.JSON(models.ListMCPProvidersResponse{Providers: providers})
}

// CreateMCPProviderHandler handles POST /api/mcp/providers
func (s *Server) CreateMCPProviderHandler(c fiber.Ctx) error {
	var req models.CreateMCPProviderRequest
	if err := c.Bind().JSON(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request: " + err.Error()})
	}
	if req.Alias == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Alias is required"})
	}
	if req.MCPURL == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "mcp_url is required"})
	}

	orgID := req.OrgID
	if orgID == "" {
		orgID = "default"
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	p := models.MCPProvider{
		OrgID:   orgID,
		Alias:   req.Alias,
		MCPURL:  req.MCPURL,
		Enabled: enabled,
	}
	err := s.db.Pool.QueryRow(c.Context(), `
		INSERT INTO mcp_providers (org_id, alias, mcp_url, enabled)
		VALUES ($1, $2, $3, $4)
		RETURNING id, created_at`,
		p.OrgID, p.Alias, p.MCPURL, p.Enabled,
	).Scan(&p.ID, &p.CreatedAt)
	if err != nil {
		s.logger.Error().Err(err).Str("alias", p.Alias).Msg("Failed to create mcp provider")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create provider"})
	}

	s.logger.Info().Str("provider_id", p.ID).Str("alias", p.Alias).Msg("MCP provider created")
	return c.Status(fiber.StatusCreated).JSON(p)
}

// UpdateMCPProviderHandler handles PUT /api/mcp/providers/:id
func (s *Server) UpdateMCPProviderHandler(c fiber.Ctx) error {
	id := c.Params("id")
	if _, err := uuid.Parse(id); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid provider ID"})
	}

	var req models.CreateMCPProviderRequest
	if err := c.Bind().JSON(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request: " + err.Error()})
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	p := models.MCPProvider{ID: id, Enabled: enabled}
	err := s.db.Pool.QueryRow(c.Context(), `
		UPDATE mcp_providers
		SET mcp_url = CASE WHEN $2 <> '' THEN $2 ELSE mcp_url END, enabled = $3
		WHERE id = $1
		RETURNING org_id, alias, mcp_url, enabled, created_at`,
		id, req.MCPURL, enabled,
	).Scan(&p.OrgID, &p.Alias, &p.MCPURL, &p.Enabled, &p.CreatedAt)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Provider not found"})
		}
		s.logger.Error().Err(err).Str("provider_id", id).Msg("Failed to update mcp provider")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update provider"})
	}

	s.logger.Info().Str("provider_id", id).Str("alias", p.Alias).Msg("MCP provider updated")
	return c.JSON(p)
}

// DeleteMCPProviderHandler handles DELETE /api/mcp/providers/:id
func (s *Server) DeleteMCPProviderHandler(c fiber.Ctx) error {
	id := c.Params("id")
	if _, err := uuid.Parse(id); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid provider ID"})
	}

	tag, err := s.db.Pool.Exec(c.Context(), `DELETE FROM mcp_providers WHERE id = $1`, id)
	if err != nil {
		s.logger.Error().Err(err).Str("provider_id", id).Msg("Failed to delete mcp provider")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete provider"})
	}
	if tag.RowsAffected() == 0 {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Provider not found"})
	}

	s.logger.Info().Str("provider_id", id).Msg("MCP provider deleted")
	return c.SendStatus(fiber.StatusNoContent)
}

// ListMCPBindingsHandler handles GET /api/projects/:id/mcp-bindings
func (s *Server) ListMCPBindingsHandler(c fiber.Ctx) error {
	projectID := c.Params("id")

	rows, err := s.db.Pool.Query(c.Context(), `
		SELECT id, project_id, provider_id, permission, created_at
		FROM project_mcp_bindings
		WHERE project_id = $1
		ORDER BY created_at ASC`, projectID)
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to list mcp bindings")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to list bindings"})
	}
	defer rows.Close()

	bindings := make([]models.MCPBinding, 0)
	for rows.Next() {
		var b models.MCPBinding
		if err := rows.Scan(&b.ID, &b.ProjectID, &b.ProviderID, &b.Permission, &b.CreatedAt); err != nil {
			s.logger.Error().Err(err).Msg("Failed to scan mcp binding")
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to list bindings"})
		}
		bindings = append(bindings, b)
	}

	return c.JSON(models.ListMCPBindingsResponse{Bindings: bindings})
}

// CreateMCPBindingHandler handles POST /api/projects/:id/mcp-bindings
func (s *Server) CreateMCPBindingHandler(c fiber.Ctx) error {
	projectID := c.Params("id")

	var req models.CreateMCPBindingRequest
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

	b := models.MCPBinding{
		ProjectID:  projectID,
		ProviderID: req.ProviderID,
		Permission: permission,
	}
	err := s.db.Pool.QueryRow(c.Context(), `
		INSERT INTO project_mcp_bindings (project_id, provider_id, permission)
		VALUES ($1, $2, $3)
		RETURNING id, created_at`,
		projectID, req.ProviderID, permission,
	).Scan(&b.ID, &b.CreatedAt)
	if err != nil {
		s.logger.Error().Err(err).Msg("Failed to create mcp binding")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create binding"})
	}

	s.logger.Info().Str("binding_id", b.ID).Str("project_id", projectID).Msg("MCP binding created")
	return c.Status(fiber.StatusCreated).JSON(b)
}

// DeleteMCPBindingHandler handles DELETE /api/projects/:id/mcp-bindings/:binding_id
func (s *Server) DeleteMCPBindingHandler(c fiber.Ctx) error {
	bindingID := c.Params("binding_id")
	if _, err := uuid.Parse(bindingID); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid binding ID"})
	}

	tag, err := s.db.Pool.Exec(c.Context(), `DELETE FROM project_mcp_bindings WHERE id = $1`, bindingID)
	if err != nil {
		s.logger.Error().Err(err).Str("binding_id", bindingID).Msg("Failed to delete mcp binding")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete binding"})
	}
	if tag.RowsAffected() == 0 {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Binding not found"})
	}

	s.logger.Info().Str("binding_id", bindingID).Msg("MCP binding deleted")
	return c.SendStatus(fiber.StatusNoContent)
}
