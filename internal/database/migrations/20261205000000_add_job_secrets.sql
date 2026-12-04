-- +goose Up
-- +goose StatementBegin
ALTER TABLE jobs
ADD COLUMN IF NOT EXISTS secrets JSONB NOT NULL DEFAULT '{}';

COMMENT ON COLUMN jobs.secrets IS 'Job secrets stored as JSONB map (plaintext, encryption deferred to future work)';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE jobs
DROP COLUMN IF EXISTS secrets;
-- +goose StatementEnd
