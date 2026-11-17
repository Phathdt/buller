package runner

import (
	"fmt"

	"github.com/phathdt/buller/internal/models"
	"gopkg.in/yaml.v3"
)

// ParseWorkflow parses YAML workflow definition to Workflow struct
func ParseWorkflow(workflowYAML string) (*models.Workflow, error) {
	var workflow models.Workflow
	if err := yaml.Unmarshal([]byte(workflowYAML), &workflow); err != nil {
		return nil, fmt.Errorf("failed to parse workflow YAML: %w", err)
	}

	if workflow.Name == "" {
		return nil, fmt.Errorf("workflow name is required")
	}

	if len(workflow.Jobs) == 0 {
		return nil, fmt.Errorf("workflow must have at least one job")
	}

	// Validate jobs have steps
	for jobName, job := range workflow.Jobs {
		if len(job.Steps) == 0 {
			return nil, fmt.Errorf("job %s has no steps", jobName)
		}
		for i, step := range job.Steps {
			if step.Run == "" {
				return nil, fmt.Errorf("job %s step %d has empty run command", jobName, i)
			}
		}
	}

	return &workflow, nil
}
