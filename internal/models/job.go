package models

import "time"

// JobStatus represents the state of a job
//
//	@name	JobStatus
type JobStatus string

const (
	JobStatusPending JobStatus = "pending"
	JobStatusQueued  JobStatus = "queued"
	JobStatusRunning JobStatus = "running"
	JobStatusSuccess JobStatus = "success"
	JobStatusFailure JobStatus = "failure"
	JobStatusSkipped JobStatus = "skipped"
)

// Job represents a job in the queue
//
//	@name	Job
type Job struct {
	ID             int64             `json:"id"`
	Name           string            `json:"name"`
	WorkflowYAML   string            `json:"workflow_yaml"`
	Labels         []string          `json:"labels"`
	EnvVars        map[string]string `json:"env_vars"`
	Secrets        map[string]string `json:"secrets,omitempty"`
	Status         JobStatus         `json:"status"`
	Attempt        int               `json:"attempt"`
	MaxAttempts    int               `json:"max_attempts"`
	LastError      *string           `json:"last_error,omitempty"`
	Priority       int               `json:"priority"`
	ScheduledAt    time.Time         `json:"scheduled_at"`
	TimeoutSeconds int               `json:"timeout_seconds"`
	LeaseUntil     *time.Time        `json:"lease_until,omitempty"`
	RunnerID       *string           `json:"runner_id,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
	StartedAt      *time.Time        `json:"started_at,omitempty"`
	CompletedAt    *time.Time        `json:"completed_at,omitempty"`
	WorkflowRunID  *int64            `json:"workflow_run_id,omitempty"`
	JobName        *string           `json:"job_name,omitempty"`
	Needs          []string          `json:"needs,omitempty"`
	AgentSessionID *string           `json:"agent_session_id,omitempty"`
	ContainerHost  *string           `json:"container_host,omitempty"`
	ContainerPort  *int              `json:"container_port,omitempty"`
}

// CreateJobRequest represents the request to create a job
//
//	@name	CreateJobRequest
type CreateJobRequest struct {
	Name           string            `json:"name" binding:"required"`
	WorkflowYAML   string            `json:"workflow_yaml" binding:"required"`
	Labels         []string          `json:"labels"`
	EnvVars        map[string]string `json:"env_vars"`
	Secrets        map[string]string `json:"secrets,omitempty"`
	Priority       int               `json:"priority"`
	MaxAttempts    int               `json:"max_attempts"`
	TimeoutSeconds int               `json:"timeout_seconds"`
	WorkflowRunID  *int64            `json:"workflow_run_id,omitempty"`
	JobName        *string           `json:"job_name,omitempty"`
	Needs          []string          `json:"needs,omitempty"`
}

// JobLog represents a single log line from a job step
//
//	@name	JobLog
type JobLog struct {
	JobID     int64     `json:"job_id"`
	Step      string    `json:"step"`
	Seq       int       `json:"seq"`
	Timestamp time.Time `json:"timestamp"`
	Line      string    `json:"line"`
	Stream    string    `json:"stream"` // stdout or stderr
}

// LogStream represents streaming log format for SSE
type LogStream string

const (
	LogStreamStdout LogStream = "stdout"
	LogStreamStderr LogStream = "stderr"
)

// StepOutput là output của một step, lưu DB để dùng trong expression ${{ steps.id.outputs.x }}
//
//	@name	StepOutput
type StepOutput struct {
	JobID  int64  `json:"job_id"`
	StepID string `json:"step_id"`
	Key    string `json:"key"`
	Value  string `json:"value"`
}
