-- name: UpsertStepOutput :exec
INSERT INTO step_outputs (job_id, step_id, key, value)
VALUES ($1, $2, $3, $4)
ON CONFLICT (job_id, step_id, key)
DO UPDATE SET value = EXCLUDED.value;

-- name: GetStepOutputs :many
SELECT key, value FROM step_outputs
WHERE job_id = $1 AND step_id = $2
ORDER BY key;

-- name: GetAllStepOutputs :many
SELECT step_id, key, value FROM step_outputs
WHERE job_id = $1
ORDER BY step_id, key;
