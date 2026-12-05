package models

// ListJobsResponse represents the response for listing jobs
type ListJobsResponse struct {
	Jobs  []*Job `json:"jobs"`
	Total int64  `json:"total"`
}

// GetLogsResponse represents the response for getting job logs
type GetLogsResponse struct {
	Logs []JobLog `json:"logs"`
}

// ListRunnersResponse represents the response for listing runners
type ListRunnersResponse struct {
	Runners []*Runner `json:"runners"`
	Total   int       `json:"total"`
}

// CreateJobResponse represents the response after creating a job
type CreateJobResponse struct {
	ID      int64  `json:"id"`
	Message string `json:"message"`
}

// ErrorResponse represents an error response
type ErrorResponse struct {
	Error string `json:"error"`
}

// CompletionEvent represents the SSE completion event
type CompletionEvent struct {
	Type   string `json:"type"`
	Status string `json:"status"`
}

// CreateRunResponse represents the response after creating a workflow run
type CreateRunResponse struct {
	RunID   int64        `json:"run_id"`
	Jobs    []RunJobInfo `json:"jobs"`
	Message string       `json:"message"`
}

// RunJobInfo contains basic info about a job in a workflow run
type RunJobInfo struct {
	ID      int64    `json:"id"`
	JobName string   `json:"job_name"`
	Status  string   `json:"status"`
	Needs   []string `json:"needs"`
}

// WorkflowRunResponse represents the response for GET /api/runs/:id
type WorkflowRunResponse struct {
	ID        int64        `json:"id"`
	Name      string       `json:"name"`
	Status    string       `json:"status"`
	CreatedAt string       `json:"created_at"`
	Jobs      []RunJobInfo `json:"jobs"`
}

// RunLogEntry represents a single log entry from a run with job context
type RunLogEntry struct {
	JobID     int64  `json:"job_id"`
	JobName   string `json:"job_name"`
	Step      string `json:"step"`
	Seq       int    `json:"seq"`
	Timestamp string `json:"timestamp"`
	Line      string `json:"line"`
	Stream    string `json:"stream"`
}

// GetRunLogsResponse represents the response for GET /api/runs/:id/logs
type GetRunLogsResponse struct {
	Logs []RunLogEntry `json:"logs"`
}

// ArtifactResponse represents a single artifact
type ArtifactResponse struct {
	ID            int64      `json:"id"`
	JobID         int64      `json:"job_id"`
	WorkflowRunID *int64     `json:"workflow_run_id,omitempty"`
	Name          string     `json:"name"`
	SizeBytes     int64      `json:"size_bytes"`
	CreatedAt     string     `json:"created_at"`
	ExpiresAt     *string    `json:"expires_at,omitempty"`
}

// ListArtifactsResponse represents the response for listing artifacts
type ListArtifactsResponse struct {
	Artifacts []ArtifactResponse `json:"artifacts"`
}

// ApproveJobResponse represents the response after approving a job
type ApproveJobResponse struct {
	Status  string `json:"status"`
	JobID   int64  `json:"job_id"`
	Message string `json:"message"`
}

// RejectJobRequest represents the request to reject a job
type RejectJobRequest struct {
	Reason string `json:"reason"`
}

// RejectJobResponse represents the response after rejecting a job
type RejectJobResponse struct {
	Status  string `json:"status"`
	JobID   int64  `json:"job_id"`
	Message string `json:"message"`
}

// ListJobsWaitingApprovalResponse represents the response for listing jobs waiting approval
type ListJobsWaitingApprovalResponse struct {
	Jobs  []Job `json:"jobs"`
	Count int   `json:"count"`
}

// SendMessageRequest represents the request to send a message to an agent
type SendMessageRequest struct {
	Message string `json:"message"`
}

// SendMessageResponse represents the response from an agent
type SendMessageResponse struct {
	Response  string `json:"response"`
	SessionID string `json:"session_id"`
}
