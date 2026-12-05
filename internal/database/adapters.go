package database

import (
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/phathdt/buller/internal/models"
)

// Adapter functions to convert between sqlc and internal models

// ToInternalJob converts sqlc.Job to models.Job
func ToInternalJob(j sqlc.Job) (*models.Job, error) {
	// Parse env_vars from JSON
	var envVars map[string]string
	if len(j.EnvVars) > 0 {
		if err := json.Unmarshal(j.EnvVars, &envVars); err != nil {
			return nil, err
		}
	} else {
		envVars = make(map[string]string)
	}

	// Parse secrets from JSON
	var secrets map[string]string
	if len(j.Secrets) > 0 {
		if err := json.Unmarshal(j.Secrets, &secrets); err != nil {
			return nil, err
		}
	} else {
		secrets = make(map[string]string)
	}

	job := &models.Job{
		ID:             j.ID,
		Name:           j.Name,
		WorkflowYAML:   j.WorkflowYaml,
		Labels:         j.Labels,
		EnvVars:        envVars,
		Secrets:        secrets,
		Status:         models.JobStatus(j.Status),
		Attempt:        int(j.Attempt),
		MaxAttempts:    int(j.MaxAttempts),
		Priority:       int(j.Priority),
		ScheduledAt:    pgTimestampToTime(j.ScheduledAt),
		TimeoutSeconds: int(j.TimeoutSeconds),
		CreatedAt:      pgTimestampToTime(j.CreatedAt),
	}

	// Handle nullable fields
	if j.LastError != nil {
		job.LastError = j.LastError
	}
	if j.LeaseUntil.Valid {
		t := j.LeaseUntil.Time
		job.LeaseUntil = &t
	}
	if j.RunnerID != nil {
		job.RunnerID = j.RunnerID
	}
	if j.StartedAt.Valid {
		t := j.StartedAt.Time
		job.StartedAt = &t
	}
	if j.CompletedAt.Valid {
		t := j.CompletedAt.Time
		job.CompletedAt = &t
	}
	if j.WorkflowRunID != nil {
		job.WorkflowRunID = j.WorkflowRunID
	}
	if j.JobName != nil {
		job.JobName = j.JobName
	}
	if j.Needs != nil {
		job.Needs = j.Needs
	}
	if j.AgentSessionID != nil {
		job.AgentSessionID = j.AgentSessionID
	}
	if j.ContainerHost != nil {
		job.ContainerHost = j.ContainerHost
	}
	if j.ContainerPort != nil {
		port := int(*j.ContainerPort)
		job.ContainerPort = &port
	}

	return job, nil
}

// ToInternalJobLog converts sqlc.JobLog to models.JobLog
func ToInternalJobLog(l sqlc.JobLog) models.JobLog {
	return models.JobLog{
		JobID:     l.JobID,
		Step:      l.Step,
		Seq:       int(l.Seq),
		Timestamp: pgTimestampToTime(l.Timestamp),
		Line:      l.Line,
		Stream:    l.Stream,
	}
}

// ToSqlcCreateJobParams converts CreateJobRequest to sqlc params
func ToSqlcCreateJobParams(req models.CreateJobRequest) (sqlc.CreateJobParams, error) {
	// Marshal env_vars to JSON
	envVarsJSON, err := json.Marshal(req.EnvVars)
	if err != nil {
		return sqlc.CreateJobParams{}, err
	}

	// Marshal secrets to JSON
	secretsJSON, err := json.Marshal(req.Secrets)
	if err != nil {
		return sqlc.CreateJobParams{}, err
	}

	// Set defaults
	maxAttempts := int32(req.MaxAttempts)
	if maxAttempts == 0 {
		maxAttempts = 3
	}
	timeoutSeconds := int32(req.TimeoutSeconds)
	if timeoutSeconds == 0 {
		timeoutSeconds = 21600 // 6 hours
	}
	labels := req.Labels
	if labels == nil {
		labels = []string{}
	}
	needs := req.Needs
	if needs == nil {
		needs = []string{}
	}

	return sqlc.CreateJobParams{
		Name:           req.Name,
		WorkflowYaml:   req.WorkflowYAML,
		Labels:         labels,
		EnvVars:        envVarsJSON,
		Secrets:        secretsJSON,
		Priority:       int32(req.Priority),
		MaxAttempts:    maxAttempts,
		TimeoutSeconds: timeoutSeconds,
		WorkflowRunID:  req.WorkflowRunID,
		JobName:        req.JobName,
		Needs:          needs,
	}, nil
}

// pgTimestampToTime converts pgtype.Timestamptz to time.Time
func pgTimestampToTime(ts pgtype.Timestamptz) time.Time {
	if !ts.Valid {
		return time.Time{}
	}
	return ts.Time
}

// TimeToPgTimestamp converts time.Time to pgtype.Timestamptz (exported for external use)
func TimeToPgTimestamp(t time.Time) pgtype.Timestamptz {
	if t.IsZero() {
		return pgtype.Timestamptz{Valid: false}
	}
	return pgtype.Timestamptz{Time: t, Valid: true}
}

// DurationToPgInterval converts time.Duration to pgtype.Interval
func DurationToPgInterval(d time.Duration) pgtype.Interval {
	return pgtype.Interval{
		Microseconds: d.Microseconds(),
		Valid:        true,
	}
}

// ToInternalStepOutput converts sqlc.StepOutput to models.StepOutput
func ToInternalStepOutput(s sqlc.StepOutput) models.StepOutput {
	return models.StepOutput{
		JobID:  s.JobID,
		StepID: s.StepID,
		Key:    s.Key,
		Value:  s.Value,
	}
}

// ToInternalArtifact converts sqlc.Artifact to models.Artifact
func ToInternalArtifact(a sqlc.Artifact) models.Artifact {
	artifact := models.Artifact{
		ID:        a.ID,
		JobID:     a.JobID,
		Name:      a.Name,
		S3Key:     a.S3Key,
		SizeBytes: a.SizeBytes,
		CreatedAt: pgTimestampToTime(a.CreatedAt),
	}

	// Handle nullable fields
	if a.WorkflowRunID != nil {
		artifact.WorkflowRunID = a.WorkflowRunID
	}
	if a.ExpiresAt.Valid {
		t := a.ExpiresAt.Time
		artifact.ExpiresAt = &t
	}

	return artifact
}
