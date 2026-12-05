-- name: CreateJob :one
INSERT INTO jobs (
  name,
  workflow_yaml,
  labels,
  env_vars,
  secrets,
  priority,
  max_attempts,
  timeout_seconds,
  workflow_run_id,
  job_name,
  needs
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11
)
RETURNING *;

-- name: GetJob :one
SELECT * FROM jobs
WHERE id = $1;

-- name: ListJobs :many
SELECT * FROM jobs
WHERE (sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status')::text)
ORDER BY created_at DESC
LIMIT $1
OFFSET $2;

-- name: CountJobs :one
SELECT COUNT(*) FROM jobs
WHERE (sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status')::text);

-- name: ClaimJob :one
UPDATE jobs
SET status = 'running',
    attempt = attempt + 1,
    runner_id = $1,
    lease_until = now() + $2::interval,
    started_at = CASE WHEN started_at IS NULL THEN now() ELSE started_at END
WHERE id = (
  SELECT id
  FROM jobs
  WHERE status = 'queued'
    AND scheduled_at <= now()
  ORDER BY priority DESC, created_at ASC
  FOR UPDATE SKIP LOCKED
  LIMIT 1
)
RETURNING *;

-- name: UpdateJobStatus :exec
UPDATE jobs
SET status = $2,
    completed_at = CASE WHEN $2 IN ('success', 'failure') THEN now() ELSE completed_at END,
    last_error = $3
WHERE id = $1;

-- name: Heartbeat :exec
UPDATE jobs
SET lease_until = now() + $2::interval
WHERE id = $1
  AND runner_id = $3
  AND attempt = $4;

-- name: RequeueExpiredJobs :many
UPDATE jobs
SET
  status = 'queued',
  runner_id = NULL,
  lease_until = NULL,
  updated_at = now()
WHERE status = 'running'
  AND lease_until < now()
RETURNING id, name;

-- name: RequeueJob :exec
UPDATE jobs
SET status = 'queued',
    lease_until = NULL,
    runner_id = NULL
WHERE id = $1
  AND attempt < max_attempts;

-- name: CreateLog :exec
INSERT INTO job_logs (
  job_id,
  step,
  seq,
  line,
  stream
) VALUES (
  $1, $2, $3, $4, $5
);

-- name: GetLogs :many
SELECT * FROM job_logs
WHERE job_id = $1
ORDER BY step, seq;

-- name: GetLogsByStep :many
SELECT * FROM job_logs
WHERE job_id = $1 AND step = $2
ORDER BY seq;

-- name: GetLatestLogs :many
SELECT * FROM job_logs
WHERE job_id = $1
  AND timestamp > $2
ORDER BY timestamp, step, seq;

-- name: UpdateJobActivity :exec
UPDATE jobs
SET last_activity_at = now()
WHERE id = $1;

-- name: UpdateJobSession :exec
UPDATE jobs
SET agent_session_id = $2
WHERE id = $1;

-- name: UpdateJobContainerInfo :exec
UPDATE jobs
SET container_host = $2,
    container_port = $3
WHERE id = $1;

-- name: UpdateJobApprovalStatus :exec
UPDATE jobs
SET status = $2,
    approval_required = $3
WHERE id = $1;

-- name: ApproveJob :exec
UPDATE jobs
SET status = $2,
    approved_by = $3,
    approved_at = now()
WHERE id = $1;

-- name: RejectJob :exec
UPDATE jobs
SET status = $2,
    last_error = $3
WHERE id = $1;

-- name: GetJobsWaitingApproval :many
SELECT * FROM jobs
WHERE approval_required = true
  AND status = 'waiting_approval'
ORDER BY created_at DESC;

