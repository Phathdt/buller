-- name: CreateWorkflowRun :one
INSERT INTO workflow_runs (
  name,
  workflow_yaml
) VALUES (
  $1, $2
)
RETURNING *;

-- name: GetWorkflowRun :one
SELECT * FROM workflow_runs
WHERE id = $1;

-- name: UpdateWorkflowRunStatus :exec
UPDATE workflow_runs
SET status = $2,
    updated_at = now(),
    completed_at = CASE WHEN $2 IN ('success', 'failure') THEN now() ELSE completed_at END
WHERE id = $1;

-- name: ListJobsByRunID :many
SELECT * FROM jobs
WHERE workflow_run_id = $1
ORDER BY id;

-- name: GetPendingJobs :many
SELECT * FROM jobs
WHERE workflow_run_id = $1
  AND status = 'pending'
ORDER BY id;

-- name: SetJobQueued :exec
UPDATE jobs
SET status = 'queued',
    updated_at = now()
WHERE id = $1;

-- name: SetJobSkipped :exec
UPDATE jobs
SET status = 'skipped',
    updated_at = now(),
    completed_at = now()
WHERE id = $1;

-- name: GetActiveRuns :many
SELECT id, name, workflow_yaml, status, created_at, updated_at, completed_at FROM workflow_runs
WHERE status IN ('pending', 'running')
ORDER BY id;
