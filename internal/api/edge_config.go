package api

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/oaswrap/spec/adapter/fiberv3openapi"
	"github.com/oaswrap/spec/option"
	"github.com/phathdt/buller/internal/models"
	edgesync "github.com/phathdt/buller/internal/sync"
)

// EdgeConfigResponse mirrors the EdgeConfig payload. It is kept as a separate
// type here so the API layer is decoupled from the sync package struct.
type EdgeConfigResponse = edgesync.EdgeConfig

// IssueTokenResponse carries the signed execution JWT returned by
// POST /api/jobs/:id/token.
type IssueTokenResponse struct {
	Token string `json:"token"`
}

// registerEdgeRoutes registers the edge sync and token issuance endpoints.
// Both require the X-Service-Token header when EDGE_CP_TOKEN is configured.
func (s *Server) registerEdgeRoutes(api fiberv3openapi.Router) {
	api.Get("/edge/config", s.serviceAuth(s.EdgeConfigHandler)).With(
		option.Tags("edge"),
		option.OperationID("getEdgeConfig"),
		option.Summary("Get Edge Gateway configuration snapshot"),
		option.Description("Returns all LLM and MCP provider configs and project bindings for Edge Gateway cache sync"),
		option.Response(fiber.StatusOK, new(EdgeConfigResponse)),
		option.Response(fiber.StatusUnauthorized, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)

	api.Post("/jobs/:id/token", s.serviceAuth(s.IssueTokenHandler)).With(
		option.Tags("edge"),
		option.OperationID("issueJobToken"),
		option.Summary("Issue an execution JWT for a job"),
		option.Description("Signs an execution JWT encoding allowed providers and tool permissions for the job"),
		option.Response(fiber.StatusOK, new(IssueTokenResponse)),
		option.Response(fiber.StatusUnauthorized, new(models.ErrorResponse)),
		option.Response(fiber.StatusBadRequest, new(models.ErrorResponse)),
		option.Response(fiber.StatusNotFound, new(models.ErrorResponse)),
		option.Response(fiber.StatusInternalServerError, new(models.ErrorResponse)),
	)
}

// serviceAuth wraps a Fiber handler with X-Service-Token validation. When
// EDGE_CP_TOKEN is empty the check is skipped (open in development setups).
func (s *Server) serviceAuth(next fiber.Handler) fiber.Handler {
	return func(c fiber.Ctx) error {
		if s.cfg != nil && s.cfg.EdgeCPToken != "" {
			provided := c.Get("X-Service-Token")
			if provided != s.cfg.EdgeCPToken {
				return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
			}
		}
		return next(c)
	}
}

// EdgeConfigHandler handles GET /api/edge/config.
// It returns the full provider and binding catalog so the Edge Gateway can
// refresh its in-memory ProviderCache without restarting.
func (s *Server) EdgeConfigHandler(c fiber.Ctx) error {
	llmProviders, err := s.fetchLLMProviders(c)
	if err != nil {
		s.logger.Error().Err(err).Msg("edge config: failed to query llm_providers")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to build config"})
	}
	mcpProviders, err := s.fetchMCPProviders(c)
	if err != nil {
		s.logger.Error().Err(err).Msg("edge config: failed to query mcp_providers")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to build config"})
	}
	llmBindings, err := s.fetchLLMBindings(c)
	if err != nil {
		s.logger.Error().Err(err).Msg("edge config: failed to query project_llm_bindings")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to build config"})
	}
	mcpBindings, err := s.fetchMCPBindings(c)
	if err != nil {
		s.logger.Error().Err(err).Msg("edge config: failed to query project_mcp_bindings")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to build config"})
	}

	resp := EdgeConfigResponse{
		LLMProviders:       llmProviders,
		MCPProviders:       mcpProviders,
		ProjectLLMBindings: llmBindings,
		ProjectMCPBindings: mcpBindings,
	}

	// Ensure arrays are never nil in the JSON response.
	if resp.LLMProviders == nil {
		resp.LLMProviders = []edgesync.LLMProviderEntry{}
	}
	if resp.MCPProviders == nil {
		resp.MCPProviders = []edgesync.MCPProviderEntry{}
	}
	if resp.ProjectLLMBindings == nil {
		resp.ProjectLLMBindings = []edgesync.ProjectLLMBindingEntry{}
	}
	if resp.ProjectMCPBindings == nil {
		resp.ProjectMCPBindings = []edgesync.ProjectMCPBindingEntry{}
	}

	return c.JSON(resp)
}

// IssueTokenHandler handles POST /api/jobs/:id/token.
// It looks up the job and its project's provider bindings, then signs an
// execution JWT containing allowed_providers and tool_permissions. The Runner
// calls this endpoint at job dispatch time and injects the returned token as
// EDGE_JWT into the execution container.
func (s *Server) IssueTokenHandler(c fiber.Ctx) error {
	if s.tokenIssuer == nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "token issuance not configured (EDGE_JWT_SECRET missing)",
		})
	}

	jobIDStr := c.Params("id")
	jobID, err := strconv.ParseInt(jobIDStr, 10, 64)
	if err != nil || jobID <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid job ID"})
	}

	// Fetch the job to verify it exists and extract its env vars.
	// org_id and project_id are not in the current jobs table; we use sensible
	// defaults until the schema is extended with an orgs/projects layer.
	var jobEnvRaw []byte
	if err := s.db.Pool.QueryRow(c.Context(),
		`SELECT env_vars FROM jobs WHERE id = $1`, jobID,
	).Scan(&jobEnvRaw); err != nil {
		s.logger.Error().Err(err).Int64("job_id", jobID).Msg("issue token: check job exists")
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Job not found"})
	}
	jobEnv := map[string]string{}
	if len(jobEnvRaw) > 0 {
		if err := json.Unmarshal(jobEnvRaw, &jobEnv); err != nil {
			// A malformed env_vars blob must not block token issuance; treat it
			// as no env so the job still runs without push/PR claims.
			s.logger.Warn().Err(err).Int64("job_id", jobID).Msg("issue token: parse job env_vars")
			jobEnv = map[string]string{}
		}
	}

	// Collect allowed provider aliases from project bindings (LLM and MCP),
	// merging github write permission when the job opts in to BULLER_PUSH_CHANGES.
	allowedProviders, toolPerms, err := s.resolveJobProviders(c, jobID, jobEnv)
	if err != nil {
		s.logger.Error().Err(err).Int64("job_id", jobID).Msg("issue token: resolve providers")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to resolve providers"})
	}

	token, err := s.tokenIssuer.IssueForJob(
		"default", // org_id — no orgs table yet
		"default", // project_id — no projects table yet
		fmt.Sprintf("%d", jobID),
		allowedProviders,
		toolPerms,
	)
	if err != nil {
		s.logger.Error().Err(err).Int64("job_id", jobID).Msg("issue token: sign")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to issue token"})
	}

	// Log at info level without the token value.
	s.logger.Info().
		Int64("job_id", jobID).
		Int("allowed_providers", len(allowedProviders)).
		Msg("execution token issued")

	return c.JSON(IssueTokenResponse{Token: token})
}

// resolveJobProviders fetches provider and binding rows for a job and reduces
// them to the allowed provider aliases and tool permission map encoded in the
// execution token. jobEnv is the job's env_vars and is used to grant github
// write permission when the job opts in to BULLER_PUSH_CHANGES=true.
func (s *Server) resolveJobProviders(c fiber.Ctx, _ int64, jobEnv map[string]string) ([]string, map[string]string, error) {
	llmProviders, err := s.fetchLLMProviders(c)
	if err != nil {
		return nil, nil, err
	}
	llmBindings, err := s.fetchLLMBindings(c)
	if err != nil {
		return nil, nil, err
	}
	mcpProviders, err := s.fetchMCPProviders(c)
	if err != nil {
		return nil, nil, err
	}
	mcpBindings, err := s.fetchMCPBindings(c)
	if err != nil {
		return nil, nil, err
	}
	allowed, perms := resolveJobClaims(llmProviders, llmBindings, mcpProviders, mcpBindings, jobEnv)
	return allowed, perms, nil
}

// resolveJobClaims derives token claims from LLM providers/bindings, MCP
// providers/bindings, and the job's env vars. It is pure so authorization
// behavior can be unit-tested without a DB.
//
// LLM claim rules (unchanged):
//   - only enabled providers may appear in allowed_providers
//   - explicit bindings restrict to bound providers with binding permission
//   - no bindings: all enabled providers with "read"
//
// MCP / GitHub write rule:
//   - when BULLER_PUSH_CHANGES is truthy in jobEnv, the "github" alias is
//     added to allowed_providers with tool_permissions["github"] = "write",
//     provided an enabled MCP provider with alias "github" exists.
//
// Notion / Jira read rules:
//   - when BULLER_USE_NOTION is truthy in jobEnv and an enabled MCP provider
//     with alias "notion" exists, "notion" is added with permission "read".
//   - when BULLER_USE_JIRA is truthy in jobEnv and an enabled MCP provider
//     with alias "jira" exists, "jira" is added with permission "read".
const (
	envUseNotion = "BULLER_USE_NOTION"
	envUseJira   = "BULLER_USE_JIRA"
)

func resolveJobClaims(
	llmProviders []edgesync.LLMProviderEntry,
	llmBindings []edgesync.ProjectLLMBindingEntry,
	mcpProviders []edgesync.MCPProviderEntry,
	_ []edgesync.ProjectMCPBindingEntry,
	jobEnv map[string]string,
) ([]string, map[string]string) {
	allowed, perms := resolveAllowedProviders(llmProviders, llmBindings)

	// Grant github write when the job opts in to the push flow and there is an
	// enabled MCP provider with alias "github".
	if isTruthyEnv(jobEnv["BULLER_PUSH_CHANGES"]) && hasEnabledMCPProvider(mcpProviders, "github") {
		if !slices.Contains(allowed, "github") {
			allowed = append(allowed, "github")
		}
		perms["github"] = "write"
		sort.Strings(allowed)
	}

	// Grant notion read when the job opts in and an enabled notion provider exists.
	if isTruthyEnv(jobEnv[envUseNotion]) && hasEnabledMCPProvider(mcpProviders, "notion") {
		if !slices.Contains(allowed, "notion") {
			allowed = append(allowed, "notion")
		}
		perms["notion"] = "read"
		sort.Strings(allowed)
	}

	// Grant jira read when the job opts in and an enabled jira provider exists.
	if isTruthyEnv(jobEnv[envUseJira]) && hasEnabledMCPProvider(mcpProviders, "jira") {
		if !slices.Contains(allowed, "jira") {
			allowed = append(allowed, "jira")
		}
		perms["jira"] = "read"
		sort.Strings(allowed)
	}

	return allowed, perms
}

// hasEnabledMCPProvider reports whether providers contains an enabled entry
// with the given alias.
func hasEnabledMCPProvider(providers []edgesync.MCPProviderEntry, alias string) bool {
	for _, p := range providers {
		if p.Alias == alias && p.Enabled {
			return true
		}
	}
	return false
}

func isTruthyEnv(v string) bool {
	switch v {
	case "1", "true", "yes", "on", "TRUE", "YES", "ON":
		return true
	}
	return false
}
//
// Rules:
//   - only enabled providers may appear in allowed_providers
//   - when the project has explicit bindings, only bound providers are allowed
//     and each binding's permission overrides the "read" default
//   - when no bindings exist at all, all enabled providers are allowed with
//     "read" permission (permissive default until projects carry bindings)
func resolveAllowedProviders(
	providers []edgesync.LLMProviderEntry,
	bindings []edgesync.ProjectLLMBindingEntry,
) ([]string, map[string]string) {
	enabledByID := make(map[string]edgesync.LLMProviderEntry, len(providers))
	for _, p := range providers {
		if p.Enabled {
			enabledByID[p.ID] = p
		}
	}

	// Provider IDs referenced by bindings that resolve to enabled providers.
	boundPerms := make(map[string]string) // provider alias -> permission
	for _, b := range bindings {
		p, ok := enabledByID[b.ProviderID]
		if !ok {
			continue // binding to a disabled or unknown provider is ignored
		}
		perm := b.Permission
		if perm != "read" && perm != "write" {
			perm = "read"
		}
		boundPerms[p.Alias] = perm
	}

	allowed := make([]string, 0, len(enabledByID))
	perms := make(map[string]string, len(enabledByID))

	if len(boundPerms) > 0 {
		for alias, perm := range boundPerms {
			allowed = append(allowed, alias)
			perms[alias] = perm
		}
	} else {
		for _, p := range enabledByID {
			allowed = append(allowed, p.Alias)
			perms[p.Alias] = "read"
		}
	}

	sort.Strings(allowed)
	return allowed, perms
}

// fetchLLMProviders loads all LLM provider rows using the sync payload types.
func (s *Server) fetchLLMProviders(c fiber.Ctx) ([]edgesync.LLMProviderEntry, error) {
	rows, err := s.db.Pool.Query(c.Context(), `
		SELECT id, org_id, alias, base_url, enabled
		FROM llm_providers
		ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	entries := []edgesync.LLMProviderEntry{}
	for rows.Next() {
		var e edgesync.LLMProviderEntry
		if err := rows.Scan(&e.ID, &e.OrgID, &e.Alias, &e.BaseURL, &e.Enabled); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// fetchLLMBindings loads all project LLM binding rows.
func (s *Server) fetchLLMBindings(c fiber.Ctx) ([]edgesync.ProjectLLMBindingEntry, error) {
	rows, err := s.db.Pool.Query(c.Context(), `
		SELECT id, project_id, provider_id, permission
		FROM project_llm_bindings
		ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	entries := []edgesync.ProjectLLMBindingEntry{}
	for rows.Next() {
		var e edgesync.ProjectLLMBindingEntry
		if err := rows.Scan(&e.ID, &e.ProjectID, &e.ProviderID, &e.Permission); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// fetchMCPProviders loads all MCP provider rows using the sync payload types.
func (s *Server) fetchMCPProviders(c fiber.Ctx) ([]edgesync.MCPProviderEntry, error) {
	rows, err := s.db.Pool.Query(c.Context(), `
		SELECT id, org_id, alias, mcp_url, enabled
		FROM mcp_providers
		ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	entries := []edgesync.MCPProviderEntry{}
	for rows.Next() {
		var e edgesync.MCPProviderEntry
		if err := rows.Scan(&e.ID, &e.OrgID, &e.Alias, &e.MCPURL, &e.Enabled); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// fetchMCPBindings loads all project MCP binding rows.
func (s *Server) fetchMCPBindings(c fiber.Ctx) ([]edgesync.ProjectMCPBindingEntry, error) {
	rows, err := s.db.Pool.Query(c.Context(), `
		SELECT id, project_id, provider_id, permission
		FROM project_mcp_bindings
		ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	entries := []edgesync.ProjectMCPBindingEntry{}
	for rows.Next() {
		var e edgesync.ProjectMCPBindingEntry
		if err := rows.Scan(&e.ID, &e.ProjectID, &e.ProviderID, &e.Permission); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}
