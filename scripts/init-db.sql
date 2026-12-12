-- Combined schema for Docker Compose init (no goose directives).
-- Generated from migrations in order: init → add_runners → add_step_outputs → add_workflow_runs.

-- Workflow runs table (must precede jobs due to FK)
CREATE TABLE IF NOT EXISTS workflow_runs (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL,
  workflow_yaml TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  completed_at TIMESTAMPTZ,
  CONSTRAINT valid_workflow_run_status CHECK (status IN ('pending', 'running', 'success', 'failure'))
);

CREATE INDEX IF NOT EXISTS idx_workflow_runs_status ON workflow_runs (status, created_at DESC);

COMMENT ON TABLE workflow_runs IS 'Workflow run instances with multi-job DAG execution tracking';

-- Jobs table
CREATE TABLE IF NOT EXISTS jobs (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL,
  workflow_yaml TEXT NOT NULL,
  labels TEXT[] NOT NULL DEFAULT '{}',
  env_vars JSONB NOT NULL DEFAULT '{}',
  secrets JSONB NOT NULL DEFAULT '{}',
  status TEXT NOT NULL DEFAULT 'queued',
  attempt INT NOT NULL DEFAULT 0,
  max_attempts INT NOT NULL DEFAULT 3,
  last_error TEXT,
  priority INT NOT NULL DEFAULT 0,
  scheduled_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  timeout_seconds INT NOT NULL DEFAULT 21600,
  lease_until TIMESTAMPTZ,
  runner_id TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  started_at TIMESTAMPTZ,
  completed_at TIMESTAMPTZ,
  workflow_run_id BIGINT REFERENCES workflow_runs(id) ON DELETE CASCADE,
  job_name TEXT,
  needs TEXT[] NOT NULL DEFAULT '{}',
  CONSTRAINT valid_status CHECK (status IN ('pending', 'queued', 'running', 'success', 'failure', 'skipped'))
);

CREATE INDEX IF NOT EXISTS idx_jobs_claimable ON jobs (priority DESC, created_at ASC) WHERE status = 'queued';
CREATE INDEX IF NOT EXISTS idx_jobs_status ON jobs (status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_jobs_runner ON jobs (runner_id, status);
CREATE INDEX IF NOT EXISTS idx_jobs_workflow_run ON jobs (workflow_run_id);

CREATE OR REPLACE FUNCTION notify_new_job()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM pg_notify('job_queue_channel', NEW.id::text);
  RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS job_inserted ON jobs;
CREATE TRIGGER job_inserted
AFTER INSERT ON jobs
FOR EACH ROW
WHEN (NEW.status = 'queued')
EXECUTE FUNCTION notify_new_job();

CREATE TABLE IF NOT EXISTS job_logs (
  job_id BIGINT NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
  step TEXT NOT NULL,
  seq INT NOT NULL,
  timestamp TIMESTAMPTZ NOT NULL DEFAULT now(),
  line TEXT NOT NULL,
  stream TEXT NOT NULL DEFAULT 'stdout',
  PRIMARY KEY (job_id, step, seq)
);

CREATE INDEX IF NOT EXISTS idx_job_logs_lookup ON job_logs (job_id, step, seq);
CREATE INDEX IF NOT EXISTS idx_job_logs_timestamp ON job_logs (job_id, timestamp);

COMMENT ON TABLE jobs IS 'Job queue with state management and lease-based claiming';
COMMENT ON TABLE job_logs IS 'Per-step logs for each job execution';
COMMENT ON COLUMN jobs.workflow_run_id IS 'Links job to parent workflow run for DAG execution';
COMMENT ON COLUMN jobs.job_name IS 'Job name from workflow YAML (key in jobs map)';
COMMENT ON COLUMN jobs.needs IS 'Array of job names this job depends on';

-- Runners table
CREATE TABLE IF NOT EXISTS runners (
  id TEXT PRIMARY KEY,
  hostname TEXT NOT NULL,
  started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_heartbeat TIMESTAMPTZ NOT NULL DEFAULT now(),
  jobs_completed INT NOT NULL DEFAULT 0,
  jobs_failed INT NOT NULL DEFAULT 0,
  CONSTRAINT valid_heartbeat CHECK (last_heartbeat >= started_at)
);

CREATE INDEX IF NOT EXISTS idx_runners_heartbeat ON runners (last_heartbeat DESC);

COMMENT ON TABLE runners IS 'Active runners with heartbeat tracking';

-- Step outputs table
CREATE TABLE IF NOT EXISTS step_outputs (
  job_id    BIGINT  NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
  step_id   TEXT    NOT NULL,
  key       TEXT    NOT NULL,
  value     TEXT    NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (job_id, step_id, key)
);

CREATE INDEX IF NOT EXISTS idx_step_outputs_job ON step_outputs (job_id);

COMMENT ON TABLE step_outputs IS 'Per-step outputs written via GITHUB_OUTPUT or ::set-output::';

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
