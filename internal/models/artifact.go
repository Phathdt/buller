package models

import "time"

// Artifact represents build output stored in S3.
//
//	@name	Artifact
type Artifact struct {
	ID            int64      `json:"id"`
	JobID         int64      `json:"job_id"`
	WorkflowRunID *int64     `json:"workflow_run_id,omitempty"`
	Name          string     `json:"name"`
	S3Key         string     `json:"s3_key"`
	SizeBytes     int64      `json:"size_bytes"`
	CreatedAt     time.Time  `json:"created_at"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
}
