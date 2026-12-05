-- +goose Up
-- Add container host and port tracking for agent jobs
ALTER TABLE jobs
ADD COLUMN IF NOT EXISTS container_host VARCHAR(255),
ADD COLUMN IF NOT EXISTS container_port INTEGER;

COMMENT ON COLUMN jobs.container_host IS 'Host where agent container is running (for multi-runner support)';
COMMENT ON COLUMN jobs.container_port IS 'Port where agent HTTP service is listening';

CREATE INDEX IF NOT EXISTS idx_jobs_container_info
ON jobs(container_host, container_port)
WHERE status = 'running' AND container_host IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS idx_jobs_container_info;

ALTER TABLE jobs
DROP COLUMN IF EXISTS container_port,
DROP COLUMN IF EXISTS container_host;
