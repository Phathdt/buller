-- name: UpsertRunner :exec
INSERT INTO runners (id, hostname, last_heartbeat)
VALUES ($1, $2, now())
ON CONFLICT (id)
DO UPDATE SET last_heartbeat = now();

-- name: GetActiveRunners :many
SELECT * FROM runners
WHERE last_heartbeat > now() - interval '30 seconds'
ORDER BY last_heartbeat DESC;

-- name: GetAllRunners :many
SELECT * FROM runners
ORDER BY last_heartbeat DESC;

-- name: IncrementRunnerJobCompleted :exec
UPDATE runners
SET jobs_completed = jobs_completed + 1
WHERE id = $1;

-- name: IncrementRunnerJobFailed :exec
UPDATE runners
SET jobs_failed = jobs_failed + 1
WHERE id = $1;

-- name: DeleteInactiveRunners :exec
DELETE FROM runners
WHERE last_heartbeat < now() - interval '5 minutes';
