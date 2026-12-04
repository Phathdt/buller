-- +goose Up
-- Artifacts: stores metadata for build outputs in S3

CREATE TABLE IF NOT EXISTS artifacts (
  id BIGSERIAL PRIMARY KEY,
  job_id BIGINT NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
  workflow_run_id BIGINT REFERENCES workflow_runs(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  s3_key TEXT NOT NULL,
  size_bytes BIGINT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  expires_at TIMESTAMPTZ,
  UNIQUE (job_id, name)
);

CREATE INDEX IF NOT EXISTS idx_artifacts_job ON artifacts (job_id);
CREATE INDEX IF NOT EXISTS idx_artifacts_run ON artifacts (workflow_run_id);
CREATE INDEX IF NOT EXISTS idx_artifacts_expires ON artifacts (expires_at) WHERE expires_at IS NOT NULL;

COMMENT ON TABLE artifacts IS 'Build artifacts stored in S3 with retention policy';
COMMENT ON COLUMN artifacts.s3_key IS 'S3 object key for artifact storage';
COMMENT ON COLUMN artifacts.expires_at IS 'Artifact expiration time for retention cleanup';

-- +goose Down
DROP TABLE IF EXISTS artifacts;
