-- +goose Up
-- Add updated_at column for lease reaper tracking

ALTER TABLE jobs
ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT now();

-- Create trigger to auto-update updated_at
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION update_jobs_updated_at()
RETURNS TRIGGER AS $$
BEGIN
  NEW.updated_at = now();
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

DROP TRIGGER IF EXISTS jobs_updated_at_trigger ON jobs;
CREATE TRIGGER jobs_updated_at_trigger
BEFORE UPDATE ON jobs
FOR EACH ROW
EXECUTE FUNCTION update_jobs_updated_at();

-- Update existing rows
UPDATE jobs SET updated_at = COALESCE(completed_at, started_at, created_at);

COMMENT ON COLUMN jobs.updated_at IS 'Timestamp of last update, used by lease reaper';

-- +goose Down
DROP TRIGGER IF EXISTS jobs_updated_at_trigger ON jobs;
DROP FUNCTION IF EXISTS update_jobs_updated_at();

ALTER TABLE jobs
DROP COLUMN IF EXISTS updated_at;
