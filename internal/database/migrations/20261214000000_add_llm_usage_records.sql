-- +goose Up
CREATE TABLE llm_usage_records (
  id                UUID          PRIMARY KEY DEFAULT gen_random_uuid(),
  job_id            TEXT          NOT NULL,
  org_id            TEXT          NOT NULL DEFAULT 'default',
  provider          TEXT          NOT NULL,
  model             TEXT          NOT NULL,
  input_tokens      INT           NOT NULL DEFAULT 0,
  output_tokens     INT           NOT NULL DEFAULT 0,
  cache_write_tokens INT          NOT NULL DEFAULT 0,
  cache_read_tokens INT           NOT NULL DEFAULT 0,
  cost_usd          NUMERIC(12,8) NOT NULL DEFAULT 0,
  latency_ms        BIGINT        NOT NULL,
  status_code       INT           NOT NULL,
  created_at        TIMESTAMPTZ   NOT NULL DEFAULT now()
);

CREATE INDEX idx_llm_usage_job     ON llm_usage_records (job_id);
CREATE INDEX idx_llm_usage_org     ON llm_usage_records (org_id);
CREATE INDEX idx_llm_usage_created ON llm_usage_records (created_at);

-- +goose Down
DROP INDEX IF EXISTS idx_llm_usage_created;
DROP INDEX IF EXISTS idx_llm_usage_org;
DROP INDEX IF EXISTS idx_llm_usage_job;
DROP TABLE IF EXISTS llm_usage_records;
