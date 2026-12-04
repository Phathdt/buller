-- +goose Up
-- Workflow runs: manages DAG execution with multiple jobs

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

-- +goose StatementBegin
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS workflow_run_id BIGINT REFERENCES workflow_runs(id) ON DELETE CASCADE;
-- +goose StatementEnd

-- +goose StatementBegin
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS job_name TEXT;
-- +goose StatementEnd

-- +goose StatementBegin
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS needs TEXT[] NOT NULL DEFAULT '{}';
-- +goose StatementEnd

CREATE INDEX IF NOT EXISTS idx_jobs_workflow_run ON jobs (workflow_run_id);

-- Extend jobs status constraint to include 'pending' and 'skipped'
-- +goose StatementBegin
ALTER TABLE jobs DROP CONSTRAINT IF EXISTS valid_status;
-- +goose StatementEnd

-- +goose StatementBegin
ALTER TABLE jobs ADD CONSTRAINT valid_status CHECK (status IN ('pending', 'queued', 'running', 'success', 'failure', 'skipped'));
-- +goose StatementEnd

COMMENT ON COLUMN jobs.workflow_run_id IS 'Links job to parent workflow run for DAG execution';
COMMENT ON COLUMN jobs.job_name IS 'Job name from workflow YAML (key in jobs map)';
COMMENT ON COLUMN jobs.needs IS 'Array of job names this job depends on';

-- +goose Down
ALTER TABLE jobs DROP CONSTRAINT valid_status;
ALTER TABLE jobs ADD CONSTRAINT valid_status CHECK (status IN ('queued', 'running', 'success', 'failure'));

DROP INDEX IF EXISTS idx_jobs_workflow_run;

ALTER TABLE jobs DROP COLUMN needs;
ALTER TABLE jobs DROP COLUMN job_name;
ALTER TABLE jobs DROP COLUMN workflow_run_id;

DROP TABLE IF EXISTS workflow_runs;
