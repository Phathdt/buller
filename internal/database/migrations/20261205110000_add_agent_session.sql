-- +goose Up
-- +goose StatementBegin
ALTER TABLE jobs
ADD COLUMN IF NOT EXISTS agent_session_id VARCHAR(255),
ADD COLUMN IF NOT EXISTS last_activity_at TIMESTAMP;

COMMENT ON COLUMN jobs.agent_session_id IS 'Claude Agent SDK session ID for conversation resume';
COMMENT ON COLUMN jobs.last_activity_at IS 'Last message activity timestamp for idle monitoring';

CREATE INDEX IF NOT EXISTS idx_jobs_last_activity
ON jobs(last_activity_at)
WHERE status = 'running';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_jobs_last_activity;

ALTER TABLE jobs
DROP COLUMN IF EXISTS last_activity_at,
DROP COLUMN IF EXISTS agent_session_id;
-- +goose StatementEnd
