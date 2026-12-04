-- +goose Up
-- Step outputs: lưu outputs của từng step để dùng trong expression ${{ steps.id.outputs.x }}

CREATE TABLE IF NOT EXISTS step_outputs (
  job_id    BIGINT  NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
  step_id   TEXT    NOT NULL,  -- giá trị của step.id trong workflow YAML
  key       TEXT    NOT NULL,
  value     TEXT    NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (job_id, step_id, key)
);

CREATE INDEX IF NOT EXISTS idx_step_outputs_job ON step_outputs (job_id);

COMMENT ON TABLE step_outputs IS 'Outputs của từng step, dùng để evaluate ${{ steps.<id>.outputs.<key> }}';

-- +goose Down
DROP TABLE IF EXISTS step_outputs;
