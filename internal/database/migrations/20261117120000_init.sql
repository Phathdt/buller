-- +goose Up
-- Job Queue System Database Schema
-- PostgreSQL 15+

-- Jobs table: stores job definitions and state
CREATE TABLE IF NOT EXISTS jobs (
  id BIGSERIAL PRIMARY KEY,

  -- Job definition
  name TEXT NOT NULL,
  workflow_yaml TEXT NOT NULL,
  labels TEXT[] NOT NULL DEFAULT '{}',
  env_vars JSONB NOT NULL DEFAULT '{}',

  -- State machine
  status TEXT NOT NULL DEFAULT 'queued',
  -- queued: waiting for runner
  -- running: being executed
  -- success: completed successfully
  -- failure: failed after retries

  -- Execution tracking
  attempt INT NOT NULL DEFAULT 0,
  max_attempts INT NOT NULL DEFAULT 3,
  last_error TEXT,

  -- Scheduling
  priority INT NOT NULL DEFAULT 0,
  scheduled_at TIMESTAMPTZ NOT NULL DEFAULT now(),

  -- Timeout (default 6 hours = 21600 seconds)
  timeout_seconds INT NOT NULL DEFAULT 21600,

  -- Lease management
  lease_until TIMESTAMPTZ,
  runner_id TEXT,

  -- Timestamps
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  started_at TIMESTAMPTZ,
  completed_at TIMESTAMPTZ,

  -- Constraints
  CONSTRAINT valid_status CHECK (status IN ('queued', 'running', 'success', 'failure'))
);

-- Index for efficient job claiming
CREATE INDEX IF NOT EXISTS idx_jobs_claimable
ON jobs (priority DESC, created_at ASC)
WHERE status = 'queued';

-- Index for status queries
CREATE INDEX IF NOT EXISTS idx_jobs_status ON jobs (status, created_at DESC);

-- Index for runner tracking
CREATE INDEX IF NOT EXISTS idx_jobs_runner ON jobs (runner_id, status);

-- LISTEN/NOTIFY trigger for instant job notifications
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION notify_new_job()
RETURNS trigger AS $$
BEGIN
  PERFORM pg_notify('job_queue_channel', 'new_job');
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

DROP TRIGGER IF EXISTS job_inserted ON jobs;
CREATE TRIGGER job_inserted
AFTER INSERT ON jobs
FOR EACH ROW
WHEN (NEW.status = 'queued')
EXECUTE FUNCTION notify_new_job();

-- Job logs table (per step)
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

-- Comments
COMMENT ON TABLE jobs IS 'Job queue with state management and lease-based claiming';
COMMENT ON TABLE job_logs IS 'Per-step logs for each job execution';
COMMENT ON COLUMN jobs.env_vars IS 'Environment variables passed to job execution (JSONB for security)';
COMMENT ON COLUMN jobs.lease_until IS 'Lease expiration for heartbeat-based failure detection';
COMMENT ON COLUMN jobs.timeout_seconds IS 'Maximum execution time in seconds (default 6 hours)';

-- +goose Down
DROP TRIGGER IF EXISTS job_inserted ON jobs;
DROP FUNCTION IF EXISTS notify_new_job();
DROP TABLE IF EXISTS job_logs;
DROP TABLE IF EXISTS jobs;
