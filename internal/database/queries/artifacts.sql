-- name: InsertArtifact :one
INSERT INTO artifacts (
    job_id,
    workflow_run_id,
    name,
    s3_key,
    size_bytes,
    expires_at
) VALUES (
    $1, $2, $3, $4, $5, $6
) RETURNING *;

-- name: ListArtifactsByJob :many
SELECT * FROM artifacts
WHERE job_id = $1
ORDER BY created_at DESC;

-- name: ListArtifactsByRun :many
SELECT * FROM artifacts
WHERE workflow_run_id = $1
ORDER BY created_at DESC;

-- name: GetArtifact :one
SELECT * FROM artifacts
WHERE job_id = $1 AND name = $2;

-- name: GetArtifactByID :one
SELECT * FROM artifacts
WHERE id = $1;

-- name: DeleteExpiredArtifacts :many
DELETE FROM artifacts
WHERE expires_at < now()
RETURNING id, s3_key;

-- name: DeleteArtifact :exec
DELETE FROM artifacts
WHERE id = $1;
