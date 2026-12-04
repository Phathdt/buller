package runner

import (
	"fmt"

	"github.com/phathdt/buller/internal/models"
)

// JobSpec represents a job extracted from the workflow for DAG execution
type JobSpec struct {
	JobID     string            // Key from the workflow jobs map
	Needs     []string          // Dependencies
	Container string            // Container image
	Steps     []models.Step     // Job steps
	Env       map[string]string // Environment variables
}

// ExtractOrderedJobSpecs validates the workflow's job dependency graph and
// returns job specs in topological order (dependencies before dependents).
// It returns an error if a `needs` entry references an unknown job or if the
// dependency graph contains a cycle.
func ExtractOrderedJobSpecs(workflow *models.Workflow) ([]JobSpec, error) {
	jobIDs := make([]string, 0, len(workflow.Jobs))
	for jobID := range workflow.Jobs {
		jobIDs = append(jobIDs, jobID)
	}

	// Validate every needs entry references an existing job
	for jobID, job := range workflow.Jobs {
		for _, dep := range job.Needs {
			if _, ok := workflow.Jobs[dep]; !ok {
				return nil, fmt.Errorf("job '%s' has unknown dependency '%s'", jobID, dep)
			}
		}
	}

	// Kahn's algorithm: build in-degree map and adjacency (dep -> dependents)
	inDegree := make(map[string]int, len(jobIDs))
	dependents := make(map[string][]string, len(jobIDs))
	for _, jobID := range jobIDs {
		inDegree[jobID] = 0
	}
	for jobID, job := range workflow.Jobs {
		// Deduplicate repeated needs entries so in-degree stays accurate
		seen := make(map[string]bool, len(job.Needs))
		for _, dep := range job.Needs {
			if seen[dep] {
				continue
			}
			seen[dep] = true
			inDegree[jobID]++
			dependents[dep] = append(dependents[dep], jobID)
		}
	}

	// Seed queue with zero in-degree jobs (no dependencies)
	queue := make([]string, 0, len(jobIDs))
	for _, jobID := range jobIDs {
		if inDegree[jobID] == 0 {
			queue = append(queue, jobID)
		}
	}

	ordered := make([]string, 0, len(jobIDs))
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		ordered = append(ordered, current)

		for _, dependent := range dependents[current] {
			inDegree[dependent]--
			if inDegree[dependent] == 0 {
				queue = append(queue, dependent)
			}
		}
	}

	if len(ordered) != len(workflow.Jobs) {
		return nil, fmt.Errorf("cycle detected in needs: not all jobs could be ordered (%d of %d)", len(ordered), len(workflow.Jobs))
	}

	specs := make([]JobSpec, 0, len(ordered))
	for _, jobID := range ordered {
		job := workflow.Jobs[jobID]
		needs := job.Needs
		if needs == nil {
			needs = []string{}
		}
		specs = append(specs, JobSpec{
			JobID:     jobID,
			Needs:     needs,
			Container: job.Container,
			Steps:     job.Steps,
			Env:       job.Env,
		})
	}

	return specs, nil
}
