package models

// Workflow represents the parsed YAML workflow
type Workflow struct {
	Name string                 `yaml:"name"`
	Jobs map[string]WorkflowJob `yaml:"jobs"`
}

// WorkflowJob represents a job in the workflow
type WorkflowJob struct {
	Steps []Step `yaml:"steps"`
}

// Step represents a single step in a job
type Step struct {
	Name string `yaml:"name"`
	Run  string `yaml:"run"`
}
