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
