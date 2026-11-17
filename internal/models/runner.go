package models

import "time"

// Runner represents an active job runner instance
//
//	@name	Runner
type Runner struct {
	ID            string    `json:"id"`
	Hostname      string    `json:"hostname"`
	StartedAt     time.Time `json:"started_at"`
	LastHeartbeat time.Time `json:"last_heartbeat"`
	JobsCompleted int32     `json:"jobs_completed"`
	JobsFailed    int32     `json:"jobs_failed"`
	Status        string    `json:"status"` // online, offline
}

// RunnerStatus represents the online/offline status of a runner
type RunnerStatus string

const (
	RunnerStatusOnline  RunnerStatus = "online"
	RunnerStatusOffline RunnerStatus = "offline"
)
