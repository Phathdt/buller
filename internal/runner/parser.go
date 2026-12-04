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

	for jobName, job := range workflow.Jobs {
		if len(job.Steps) == 0 {
			return nil, fmt.Errorf("job %s has no steps", jobName)
		}
		for i, step := range job.Steps {
			if err := validateStep(step, jobName, i); err != nil {
				return nil, err
			}
		}
	}

	return &workflow, nil
}

// validateStep kiểm tra mỗi step phải có đúng một trong: run hoặc uses
func validateStep(step models.Step, jobName string, i int) error {
	hasRun := step.Run != ""
	hasUses := step.Uses != ""
	if !hasRun && !hasUses {
		return fmt.Errorf("job %s step %d: must have either 'run' or 'uses'", jobName, i)
	}
	if hasRun && hasUses {
		return fmt.Errorf("job %s step %d: cannot have both 'run' and 'uses'", jobName, i)
	}
	return nil
}
