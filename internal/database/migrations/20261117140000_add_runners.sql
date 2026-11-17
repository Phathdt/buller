-- +goose Up
-- Runners table: tracks active runners with heartbeat

CREATE TABLE IF NOT EXISTS runners (
  id TEXT PRIMARY KEY,
  hostname TEXT NOT NULL,
  started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_heartbeat TIMESTAMPTZ NOT NULL DEFAULT now(),

  -- Stats
  jobs_completed INT NOT NULL DEFAULT 0,
  jobs_failed INT NOT NULL DEFAULT 0,

  -- Status (online if heartbeat within last 30 seconds)
  CONSTRAINT valid_heartbeat CHECK (last_heartbeat >= started_at)
);

CREATE INDEX IF NOT EXISTS idx_runners_heartbeat ON runners (last_heartbeat DESC);

COMMENT ON TABLE runners IS 'Active runners with heartbeat tracking';
COMMENT ON COLUMN runners.last_heartbeat IS 'Last heartbeat timestamp - runner considered offline if > 30s old';

-- +goose Down
DROP TABLE IF EXISTS runners;
