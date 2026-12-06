-- +goose Up
-- Add approval-related columns to jobs table
-- For human approval gate between planning and implementation phases

ALTER TABLE jobs
ADD COLUMN IF NOT EXISTS phase VARCHAR(50),
ADD COLUMN IF NOT EXISTS planning_artifacts JSONB,
ADD COLUMN IF NOT EXISTS implementation_pr_url TEXT,
ADD COLUMN IF NOT EXISTS approval_required BOOLEAN DEFAULT false,
ADD COLUMN IF NOT EXISTS approved_by VARCHAR(255),
ADD COLUMN IF NOT EXISTS approved_at TIMESTAMP;

-- Update existing jobs to have a phase (default to NULL for non-agent jobs)
COMMENT ON COLUMN jobs.phase IS 'planning or implementation for agent jobs';
COMMENT ON COLUMN jobs.planning_artifacts IS 'JSON map of artifact names to S3 keys and artifact IDs';
COMMENT ON COLUMN jobs.implementation_pr_url IS 'GitHub PR URL created by implementation phase';
COMMENT ON COLUMN jobs.approval_required IS 'True if job has human-approve step';
COMMENT ON COLUMN jobs.approved_by IS 'User ID who approved the job';
COMMENT ON COLUMN jobs.approved_at IS 'Timestamp when job was approved';

-- Index for finding jobs waiting approval
CREATE INDEX IF NOT EXISTS idx_jobs_waiting_approval
ON jobs(id)
WHERE status = 'waiting_approval';

-- Index for phase filtering
CREATE INDEX IF NOT EXISTS idx_jobs_phase
ON jobs(phase)
WHERE status = 'running';

-- +goose Down
DROP INDEX IF EXISTS idx_jobs_phase;
DROP INDEX IF EXISTS idx_jobs_waiting_approval;

ALTER TABLE jobs
DROP COLUMN IF EXISTS approved_at,
DROP COLUMN IF EXISTS approved_by,
DROP COLUMN IF EXISTS approval_required,
DROP COLUMN IF EXISTS implementation_pr_url,
DROP COLUMN IF EXISTS planning_artifacts,
DROP COLUMN IF EXISTS phase;
