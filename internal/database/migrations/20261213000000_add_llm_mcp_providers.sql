-- +goose Up
-- Migration: add LLM provider, MCP provider, and project binding tables.

-- LLM provider configurations managed by the Control Plane.
-- org_id and project_id are TEXT because there is no orgs/projects table yet.
CREATE TABLE IF NOT EXISTS llm_providers (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  org_id TEXT NOT NULL DEFAULT 'default',
  alias TEXT NOT NULL,
  base_url TEXT NOT NULL DEFAULT '',
  enabled BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE(org_id, alias)
);

COMMENT ON TABLE llm_providers IS 'LLM provider configurations managed by the Control Plane';

-- MCP provider configurations managed by the Control Plane.
CREATE TABLE IF NOT EXISTS mcp_providers (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  org_id TEXT NOT NULL DEFAULT 'default',
  alias TEXT NOT NULL,
  mcp_url TEXT NOT NULL,
  enabled BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE(org_id, alias)
);

COMMENT ON TABLE mcp_providers IS 'MCP provider configurations managed by the Control Plane';

-- Project-level LLM provider bindings.
-- permission: "read" (default) grants access; "write" is reserved for future use.
CREATE TABLE IF NOT EXISTS project_llm_bindings (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id TEXT NOT NULL,
  provider_id UUID NOT NULL REFERENCES llm_providers(id) ON DELETE CASCADE,
  permission TEXT NOT NULL DEFAULT 'read',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE(project_id, provider_id)
);

COMMENT ON TABLE project_llm_bindings IS 'Project-level LLM provider access grants';

-- Project-level MCP provider bindings.
CREATE TABLE IF NOT EXISTS project_mcp_bindings (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id TEXT NOT NULL,
  provider_id UUID NOT NULL REFERENCES mcp_providers(id) ON DELETE CASCADE,
  permission TEXT NOT NULL DEFAULT 'read',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE(project_id, provider_id)
);

COMMENT ON TABLE project_mcp_bindings IS 'Project-level MCP provider access grants';

CREATE INDEX IF NOT EXISTS idx_llm_providers_org ON llm_providers (org_id);
CREATE INDEX IF NOT EXISTS idx_mcp_providers_org ON mcp_providers (org_id);
CREATE INDEX IF NOT EXISTS idx_project_llm_bindings_project ON project_llm_bindings (project_id);
CREATE INDEX IF NOT EXISTS idx_project_mcp_bindings_project ON project_mcp_bindings (project_id);

-- +goose Down
DROP INDEX IF EXISTS idx_project_mcp_bindings_project;
DROP INDEX IF EXISTS idx_project_llm_bindings_project;
DROP INDEX IF EXISTS idx_mcp_providers_org;
DROP INDEX IF EXISTS idx_llm_providers_org;
DROP TABLE IF EXISTS project_mcp_bindings;
DROP TABLE IF EXISTS project_llm_bindings;
DROP TABLE IF EXISTS mcp_providers;
DROP TABLE IF EXISTS llm_providers;
